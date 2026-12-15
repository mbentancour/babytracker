package crypto

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/argon2"
)

const (
	argonTime    = 3
	argonMemory  = 64 * 1024
	argonThreads = 4
	argonKeyLen  = 32
	saltLen      = 16
)

// Every hash holds argonMemory for as long as it runs, and anyone can ask for
// one by trying to sign in. So only a few run at a time and the rest wait
// their turn, though not for ever and not in unlimited numbers: past that the
// answer is ErrBusy.
const (
	argonConcurrent = 2
	argonMaxQueue   = 64
)

var (
	argonMaxWait = 10 * time.Second
	argonRunning = make(chan struct{}, argonConcurrent)
	argonQueue   = make(chan struct{}, argonConcurrent+argonMaxQueue)
)

// ErrBusy means too many password hashes are being computed already. Nothing
// is wrong with the password or the account; the attempt is worth repeating a
// little later.
var ErrBusy = errors.New("too many password checks in progress")

// argonKey is argon2.IDKey, one of argonConcurrent at a time. It gives up
// with ErrBusy when the queue is full or the wait gets too long, and with the
// context's error when the caller is no longer there to hear the answer.
func argonKey(ctx context.Context, password, salt []byte, passes, memory uint32, threads uint8, keyLen uint32) ([]byte, error) {
	select {
	case argonQueue <- struct{}{}:
		defer func() { <-argonQueue }()
	default:
		return nil, ErrBusy
	}

	wait := time.NewTimer(argonMaxWait)
	defer wait.Stop()
	select {
	case argonRunning <- struct{}{}:
		defer func() { <-argonRunning }()
	case <-wait.C:
		return nil, ErrBusy
	case <-ctx.Done():
		return nil, ctx.Err()
	}

	return argon2.IDKey(password, salt, passes, memory, threads, keyLen), nil
}

// ValidatePassword enforces the password policy applied to account creation,
// admin-assigned credentials, and password changes. Rules:
//   - at least 8 characters
//   - must contain at least three of: lowercase, uppercase, digit, symbol
//
// The symbol class is "any non-alphanumeric printable character" — we allow
// whitespace because passphrases are welcome.
func ValidatePassword(password string) error {
	if len(password) < 8 {
		return fmt.Errorf("password must be at least 8 characters")
	}
	var hasLower, hasUpper, hasDigit, hasSymbol bool
	for _, r := range password {
		switch {
		case r >= 'a' && r <= 'z':
			hasLower = true
		case r >= 'A' && r <= 'Z':
			hasUpper = true
		case r >= '0' && r <= '9':
			hasDigit = true
		default:
			hasSymbol = true
		}
	}
	classes := 0
	for _, b := range []bool{hasLower, hasUpper, hasDigit, hasSymbol} {
		if b {
			classes++
		}
	}
	if classes < 3 {
		return fmt.Errorf("password must contain at least three of: lowercase, uppercase, digit, symbol")
	}
	return nil
}

func HashPassword(ctx context.Context, password string) (string, error) {
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}

	hash, err := argonKey(ctx, []byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	if err != nil {
		return "", err
	}

	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemory,
		argonTime,
		argonThreads,
		base64.RawStdEncoding.EncodeToString(salt),
		base64.RawStdEncoding.EncodeToString(hash),
	), nil
}

// FakeVerify burns the same argon2id work as a real password check, and
// fails the same way when there is too much of it going on. Login calls it
// when the username doesn't exist so that neither the response nor its timing
// reveals which usernames are registered.
func FakeVerify(ctx context.Context, password string) error {
	salt := []byte("babytracker-fake")[:saltLen]
	_, err := argonKey(ctx, []byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return err
}

// VerifyPassword reports whether password is the one encodedHash was made
// from. The error is ErrBusy or the context's when the check could not be
// made, and something else when the hash is not one HashPassword wrote.
func VerifyPassword(ctx context.Context, password, encodedHash string) (bool, error) {
	parts := strings.Split(encodedHash, "$")
	if len(parts) != 6 {
		return false, fmt.Errorf("invalid hash format")
	}

	var version int
	var memory, passes uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil {
		return false, err
	}
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &passes, &threads); err != nil {
		return false, err
	}

	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false, err
	}

	expectedHash, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil {
		return false, err
	}

	// The cost of the check comes out of the stored hash. Hashes written here
	// all carry the parameters above; anything far from them is not worth the
	// memory, or the panic argon2 answers impossible ones with.
	if memory < 8*uint32(threads) || memory > 4*argonMemory || passes < 1 || passes > 4*argonTime ||
		threads < 1 || threads > 4*argonThreads || len(salt) < 8 || len(expectedHash) < 16 || len(expectedHash) > 64 {
		return false, fmt.Errorf("unsupported hash parameters")
	}

	computedHash, err := argonKey(ctx, []byte(password), salt, passes, memory, threads, uint32(len(expectedHash)))
	if err != nil {
		return false, err
	}

	return subtle.ConstantTimeCompare(expectedHash, computedHash) == 1, nil
}
