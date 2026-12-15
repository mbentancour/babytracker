package backup

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"

	"github.com/mbentancour/babytracker/internal/photostore"
)

const (
	sqlEntryName     = "database.sql"
	photoEntryPrefix = "photos/"

	// maxPhotoEntryBytes is the largest photo a restore writes; larger
	// entries are skipped.
	maxPhotoEntryBytes = 20 << 20
	// maxSQLBytes bounds the database dump inside an archive.
	maxSQLBytes = 4 << 30
	// maxArchiveEntries bounds how many entries an archive may hold.
	maxArchiveEntries = 500_000
	// maxDumpLineBytes is the longest single line of a dump that is accepted.
	// pg_dump can emit very long COPY rows.
	maxDumpLineBytes = 16 << 20
	// diskSpaceMargin is left free on the photos filesystem by a restore.
	diskSpaceMargin = 64 << 20
	// An archive may unpack to at most maxExpansionRatio times its own size
	// plus expansionAllowance. Dumps and photos stay far below that; gzip can
	// reach about 1000:1 on constant data.
	maxExpansionRatio  = 200
	expansionAllowance = 64 << 20
)

var (
	// ErrRestoreInProgress is returned when a restore is requested while
	// another one is still running.
	ErrRestoreInProgress = errors.New("another restore is already running")

	// ErrInvalidArchive is returned (wrapped) when the archive cannot be
	// read to its end, has no database dump, or breaks one of the limits
	// above. Nothing has been changed when it is returned.
	ErrInvalidArchive = errors.New("not a valid backup archive")

	// ErrRestrictedModeUnsupported is returned when the installed psql does
	// not know \restrict. Dumps are only ever replayed in that mode, so the
	// restore is refused; nothing has been changed.
	ErrRestrictedModeUnsupported = errors.New("the installed psql has no restricted mode (needs 17.6, 16.10, 15.14, 14.19, 13.22 or later)")

	// ErrInsufficientSpace is returned when the photos in the archive would
	// not fit on disk. Nothing has been changed when it is returned.
	ErrInsufficientSpace = errors.New("not enough free disk space for the photos in this backup")

	// ErrPassphraseRequired is returned when an encrypted backup is restored
	// without a passphrase.
	ErrPassphraseRequired = errors.New("this backup is encrypted; passphrase required")
)

// restoreMu allows one restore at a time: each one replaces the whole schema.
var restoreMu sync.Mutex

// archiveSource is a backup archive that can be read more than once.
type archiveSource struct {
	rs    io.ReadSeeker
	start int64
}

// open rewinds the archive and returns its decompressed stream.
func (s *archiveSource) open() (*gzip.Reader, error) {
	if _, err := s.rs.Seek(s.start, io.SeekStart); err != nil {
		return nil, fmt.Errorf("rewind archive: %w", err)
	}
	gz, err := gzip.NewReader(s.rs)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	return gz, nil
}

// size returns the length of the compressed archive.
func (s *archiveSource) size() (int64, error) {
	end, err := s.rs.Seek(0, io.SeekEnd)
	if err != nil {
		return 0, fmt.Errorf("measure archive: %w", err)
	}
	return end - s.start, nil
}

// cappedReader fails once more than left bytes have been read from r.
type cappedReader struct {
	r    io.Reader
	left int64
}

var errExpandsTooFar = errors.New("unpacks to far more than its size")

func (c *cappedReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.left -= int64(n)
	if c.left < 0 {
		return n, errExpandsTooFar
	}
	return n, err
}

// seekableSource returns r as an archiveSource, spooling it to a temporary
// file when it cannot seek. The returned func releases that file.
func seekableSource(r io.Reader) (*archiveSource, func(), error) {
	if rs, ok := r.(io.ReadSeeker); ok {
		start, err := rs.Seek(0, io.SeekCurrent)
		if err == nil {
			return &archiveSource{rs: rs, start: start}, func() {}, nil
		}
	}
	tmp, err := os.CreateTemp("", "babytracker-restore-*.tar.gz")
	if err != nil {
		return nil, nil, fmt.Errorf("create temp: %w", err)
	}
	release := func() {
		tmp.Close()
		os.Remove(tmp.Name())
	}
	if _, err := io.Copy(tmp, r); err != nil {
		release()
		return nil, nil, fmt.Errorf("spool archive: %w", err)
	}
	return &archiveSource{rs: tmp}, release, nil
}

// restoreFromReader replaces the database and the photos with the contents of
// a backup archive.
//
// The archive is read to its end and checked before anything is touched. The
// database is then replaced in one transaction, schema drop included, so a
// dump that fails leaves the current database as it was. Photos are written
// only after the database has been committed.
func restoreFromReader(r io.Reader, databaseURL, dataDir string, wipePhotos bool) error {
	if !restoreMu.TryLock() {
		return ErrRestoreInProgress
	}
	defer restoreMu.Unlock()

	src, release, err := seekableSource(r)
	if err != nil {
		return err
	}
	defer release()

	photosDir := filepath.Join(dataDir, "photos")
	if err := os.MkdirAll(photosDir, 0750); err != nil {
		return fmt.Errorf("create photos directory: %w", err)
	}

	if err := inspectArchive(src, photosDir); err != nil {
		return err
	}
	if err := restoreDatabaseFromArchive(src, databaseURL); err != nil {
		return err
	}
	slog.Info("database restored from backup")
	return restorePhotos(src, photosDir, wipePhotos)
}

// photoEntryName returns the file name a photo entry is restored under, or
// false for an entry that is not restored: anything that is not a regular
// file directly under photos/, has an unsafe name, or is too large.
func photoEntryName(hdr *tar.Header) (string, bool) {
	if hdr.Typeflag != tar.TypeReg || !strings.HasPrefix(hdr.Name, photoEntryPrefix) {
		return "", false
	}
	if hdr.Size < 0 || hdr.Size > maxPhotoEntryBytes {
		return "", false
	}
	name := strings.TrimPrefix(hdr.Name, photoEntryPrefix)
	if !photostore.ValidName(name) {
		return "", false
	}
	return name, true
}

// inspectArchive reads the whole archive without changing anything, so that a
// truncated or corrupt file, a missing dump, or photos that will not fit on
// disk are reported before the restore starts.
func inspectArchive(src *archiveSource, photosDir string) error {
	packed, err := src.size()
	if err != nil {
		return err
	}
	gz, err := src.open()
	if err != nil {
		return err
	}
	defer gz.Close()
	unpacked := &cappedReader{r: gz, left: packed*maxExpansionRatio + expansionAllowance}
	tr := tar.NewReader(unpacked)

	var (
		entries int
		sawSQL  bool
		needed  int64
	)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		entries++
		if entries > maxArchiveEntries {
			return fmt.Errorf("%w: more than %d entries", ErrInvalidArchive, maxArchiveEntries)
		}

		if hdr.Name == sqlEntryName {
			if hdr.Typeflag != tar.TypeReg {
				return fmt.Errorf("%w: %s is not a regular file", ErrInvalidArchive, sqlEntryName)
			}
			if sawSQL {
				return fmt.Errorf("%w: more than one %s", ErrInvalidArchive, sqlEntryName)
			}
			if hdr.Size > maxSQLBytes {
				return fmt.Errorf("%w: %s is too large", ErrInvalidArchive, sqlEntryName)
			}
			sawSQL = true
			// Dry run of what the restore will feed to psql, so a dump it
			// cannot process is found now rather than halfway through.
			if err := sanitizeDump(io.Discard, tr); err != nil {
				return fmt.Errorf("%w: %s: %v", ErrInvalidArchive, sqlEntryName, err)
			}
			continue
		}

		if name, ok := photoEntryName(hdr); ok {
			// A file already on disk with the same size is replaced in
			// place and needs no extra room.
			if st, err := os.Lstat(filepath.Join(photosDir, name)); err != nil || st.Size() != hdr.Size {
				needed += hdr.Size
			}
		}
	}
	// Read on to the end of the compressed stream so its checksum is checked.
	if _, err := io.Copy(io.Discard, unpacked); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidArchive, err)
	}
	if !sawSQL {
		return fmt.Errorf("%w: no %s", ErrInvalidArchive, sqlEntryName)
	}
	if free, ok := freeDiskBytes(photosDir); ok && uint64(needed)+diskSpaceMargin > free {
		return ErrInsufficientSpace
	}
	return nil
}

// restoreDatabaseFromArchive replays the archive's database dump.
func restoreDatabaseFromArchive(src *archiveSource, databaseURL string) error {
	gz, err := src.open()
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return fmt.Errorf("%w: no %s", ErrInvalidArchive, sqlEntryName)
		}
		if err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidArchive, err)
		}
		if hdr.Name == sqlEntryName && hdr.Typeflag == tar.TypeReg {
			return restoreDatabase(tr, databaseURL)
		}
	}
}

// restorePrologue empties the database. It runs inside the same transaction
// as the dump, so a restore that fails later leaves the old data in place.
const restorePrologue = "SET client_min_messages = warning;\n" +
	"DROP SCHEMA IF EXISTS public CASCADE;\nCREATE SCHEMA public;\n"

// restoreEpilogue runs after the dump, still inside the transaction. It
// refuses a dump that would leave the instance without any account, and signs
// every session out: the sessions in the dump are as old as the backup and
// may have been revoked since.
const restoreEpilogue = `
DO $babytracker_restore$
BEGIN
  IF to_regclass('public.users') IS NULL THEN
    RAISE EXCEPTION 'backup has no users table';
  END IF;
  IF NOT EXISTS (SELECT 1 FROM public.users) THEN
    RAISE EXCEPTION 'backup has no user accounts';
  END IF;
  IF to_regclass('public.refresh_tokens') IS NOT NULL THEN
    DELETE FROM public.refresh_tokens;
  END IF;
END
$babytracker_restore$;
`

// restoreDatabase replays a pg_dump script through psql.
//
// The script comes from an uploaded or downloaded file, so it is not trusted.
// psql would run any backslash command found in it (\! starts a shell), so
// the whole replay happens in psql's restricted mode, entered with a key
// generated here: until the matching \unrestrict that this function appends,
// psql refuses every backslash command. A psql without that mode stops at the
// first line, before anything is changed.
//
// Schema drop, dump and final checks share one transaction.
func restoreDatabase(dump io.Reader, databaseURL string) error {
	env, err := pgEnv(databaseURL)
	if err != nil {
		return err
	}
	key, err := restrictKey()
	if err != nil {
		return err
	}

	cmd := exec.Command("psql", "-X", "-q", "-v", "ON_ERROR_STOP=1", "--single-transaction", "-f", "-")
	cmd.Env = env
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return fmt.Errorf("psql stdin: %w", err)
	}
	stderr := &cappedBuffer{max: 64 << 10}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start psql: %w", err)
	}

	feedErr := writeRestoreScript(stdin, dump, key)
	if feedErr != nil && !errors.Is(feedErr, syscall.EPIPE) {
		// psql commits when its input ends. After a failed write that would
		// commit part of a dump, so stop it instead: the server rolls back.
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if feedErr == nil && waitErr == nil {
		return nil
	}

	msg := strings.TrimSpace(stderr.String())
	if strings.Contains(msg, `invalid command \restrict`) {
		return ErrRestrictedModeUnsupported
	}
	var exitErr *exec.ExitError
	if errors.As(waitErr, &exitErr) && exitErr.ExitCode() > 0 && msg != "" {
		return fmt.Errorf("database restore: psql: %s", msg)
	}
	if feedErr != nil {
		return fmt.Errorf("database restore: %w", feedErr)
	}
	return fmt.Errorf("database restore: %w", waitErr)
}

// writeRestoreScript writes the complete psql input for a restore and closes
// w. On error w is left open: see restoreDatabase.
func writeRestoreScript(w io.WriteCloser, dump io.Reader, key string) error {
	bw := bufio.NewWriterSize(w, 1<<20)
	fmt.Fprintf(bw, "\\restrict %s\n", key)
	bw.WriteString(restorePrologue)
	if err := sanitizeDump(bw, dump); err != nil {
		return err
	}
	bw.WriteString(restoreEpilogue)
	fmt.Fprintf(bw, "\\unrestrict %s\n", key)
	if err := bw.Flush(); err != nil {
		return err
	}
	return w.Close()
}

// restrictKey returns a random key for psql's \restrict. psql accepts
// alphanumeric keys only.
func restrictKey() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate restore key: %w", err)
	}
	for i, b := range buf {
		buf[i] = alphabet[int(b)%len(alphabet)]
	}
	return string(buf), nil
}

// cappedBuffer keeps the first max bytes written to it and drops the rest.
type cappedBuffer struct {
	buf bytes.Buffer
	max int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		if len(p) > room {
			c.buf.Write(p[:room])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string { return c.buf.String() }

// incompatibleSetPrefixes lists `SET <param> = ...;` statements that newer
// pg_dump versions emit but older PostgreSQL servers reject. Lines beginning
// with any of these (after trimming whitespace) are dropped before the dump
// is fed to psql, so a version-skew between the dump producer and the server
// doesn't break restore. Match is case-insensitive on the parameter name.
var incompatibleSetPrefixes = []string{
	"SET transaction_timeout",                 // PG 17+
	"SET idle_in_transaction_session_timeout", // PG 9.6+ but absent in some forks
}

var (
	// copyStartRe matches the statement pg_dump puts in front of a table's
	// rows. The rows follow, one per line, up to a line holding only "\.".
	copyStartRe = regexp.MustCompile(`^COPY .+ FROM stdin;\s*$`)
	// restrictRe matches the \restrict and \unrestrict lines that pg_dump
	// itself writes around a dump.
	restrictRe = regexp.MustCompile(`^\\(un)?restrict(\s|$)`)
)

// sanitizeDump copies a pg_dump script from r to w, line by line, leaving out
// the lines a restore must not replay:
//
//   - the dump's own \restrict and \unrestrict: the restore wraps the whole
//     script in a restricted section of its own, inside which psql rejects
//     them;
//   - SET statements for parameters the running server may not have.
//
// Table rows (the lines between COPY ... FROM stdin; and "\.") are data and
// pass through untouched.
//
// This is not what keeps a hostile dump from running commands; psql's
// restricted mode is. Leaving out a line can only make a dump fail.
func sanitizeDump(w io.Writer, r io.Reader) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), maxDumpLineBytes)
	newline := []byte("\n")
	inCopy := false
	for scanner.Scan() {
		line := scanner.Bytes()
		if inCopy {
			if bytes.Equal(bytes.TrimRight(line, "\r"), []byte(`\.`)) {
				inCopy = false
			}
		} else {
			if restrictRe.Match(line) || isIncompatibleSet(line) {
				continue
			}
			if copyStartRe.Match(line) {
				inCopy = true
			}
		}
		if _, err := w.Write(line); err != nil {
			return err
		}
		if _, err := w.Write(newline); err != nil {
			return err
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if inCopy {
		// What the restore appends to the dump would be read as table rows.
		return errors.New("dump ends in the middle of a table's data")
	}
	return nil
}

func isIncompatibleSet(line []byte) bool {
	trimmed := strings.ToUpper(strings.TrimLeft(string(line), " \t"))
	for _, p := range incompatibleSetPrefixes {
		if strings.HasPrefix(trimmed, strings.ToUpper(p)) {
			return true
		}
	}
	return false
}

// restorePhotos writes the archive's photos into photosDir. It runs after the
// database has been committed; a photo that cannot be written is logged and
// skipped.
func restorePhotos(src *archiveSource, photosDir string, wipe bool) error {
	gz, err := src.open()
	if err != nil {
		return err
	}
	defer gz.Close()
	tr := tar.NewReader(gz)

	// Optional wipe of existing photos so post-backup additions don't linger
	// as orphans. NOT done when the photos directory is shared with other
	// apps (e.g. Home Assistant's media folder configured via MEDIA_PATH) —
	// those callers leave wipe=false. Dot-files (the thumbnail cache) are
	// regenerated lazily and handled below.
	if wipe {
		if entries, err := os.ReadDir(photosDir); err == nil {
			for _, e := range entries {
				if e.IsDir() || !photostore.ValidName(e.Name()) {
					continue
				}
				_ = photostore.Remove(photosDir, e.Name())
			}
		}
	}

	// Always invalidate the thumbnail cache — cached thumbs keyed by basename
	// would otherwise be served for restored photos whose content differs
	// from what was on disk pre-restore. The `.thumbs` tree is pure cache,
	// regenerated on next request.
	os.RemoveAll(filepath.Join(photosDir, ".thumbs"))

	restored, failed := 0, 0
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		name, ok := photoEntryName(hdr)
		if !ok {
			continue
		}
		if err := writePhoto(photosDir, name, tr, hdr); err != nil {
			failed++
			slog.Warn("failed to restore photo", "file", name, "error", err)
			continue
		}
		restored++
	}
	slog.Info("photos restored from backup", "restored", restored, "failed", failed)
	return nil
}

// writePhoto stores one photo under its final name by way of a temporary file
// in the same directory, so a partly written file never takes a photo's place
// and an existing symlink is replaced rather than followed.
func writePhoto(dir, name string, r io.Reader, hdr *tar.Header) error {
	tmp, err := os.CreateTemp(dir, ".restore-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	_, err = io.Copy(tmp, r)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmpPath, 0644)
	}
	if err == nil && !hdr.ModTime.IsZero() {
		_ = os.Chtimes(tmpPath, hdr.ModTime, hdr.ModTime)
	}
	if err == nil {
		err = os.Rename(tmpPath, filepath.Join(dir, name))
	}
	if err != nil {
		os.Remove(tmpPath)
	}
	return err
}
