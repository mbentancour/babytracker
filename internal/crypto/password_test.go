package crypto

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/argon2"
)

func TestValidatePassword(t *testing.T) {
	cases := []struct {
		name    string
		pw      string
		wantErr bool
	}{
		{"7 chars fails", "Abc12!x", true},
		{"8 chars three classes ok", "Abcde12!", false},
		{"8 chars two classes fails", "abcdefgh", true},
		{"all lower fails", "abcdefghijkl", true},
		{"long mixed ok", "CorrectHorseBatteryStaple1", false},
		{"whitespace counts as symbol", "a b c 1A", false},
		{"empty fails", "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := ValidatePassword(c.pw)
			if (err != nil) != c.wantErr {
				t.Fatalf("got err=%v, wantErr=%v", err, c.wantErr)
			}
		})
	}
}

func TestHashAndVerifyPassword(t *testing.T) {
	ctx := context.Background()
	hash, err := HashPassword(ctx, "Correct-Horse-9")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if ok, err := VerifyPassword(ctx, "Correct-Horse-9", hash); err != nil || !ok {
		t.Errorf("the right password: ok=%v err=%v", ok, err)
	}
	if ok, err := VerifyPassword(ctx, "Correct-Horse-8", hash); err != nil || ok {
		t.Errorf("a wrong password: ok=%v err=%v", ok, err)
	}
}

// Hashes written with the parameters of earlier releases still verify.
func TestVerifyPasswordAcceptsEarlierParameters(t *testing.T) {
	salt := []byte("0123456789abcdef")
	key := argon2.IDKey([]byte("Correct-Horse-9"), salt, 1, 64*1024, 4, 32)
	hash := fmt.Sprintf("$argon2id$v=%d$m=65536,t=1,p=4$%s$%s", argon2.Version,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
	if ok, err := VerifyPassword(context.Background(), "Correct-Horse-9", hash); err != nil || !ok {
		t.Errorf("ok=%v err=%v", ok, err)
	}
}

// The work a check costs is written in the stored hash. One that asks for
// gigabytes, or for parameters argon2 panics on, is refused before any of it
// is done.
func TestVerifyPasswordRefusesUnreasonableParameters(t *testing.T) {
	salt := base64.RawStdEncoding.EncodeToString([]byte("0123456789abcdef"))
	key := base64.RawStdEncoding.EncodeToString(make([]byte, 32))
	cases := map[string]string{
		"4 GiB of memory":   "$argon2id$v=19$m=4194304,t=3,p=4$" + salt + "$" + key,
		"a thousand passes": "$argon2id$v=19$m=65536,t=1000,p=4$" + salt + "$" + key,
		"no passes":         "$argon2id$v=19$m=65536,t=0,p=4$" + salt + "$" + key,
		"no threads":        "$argon2id$v=19$m=65536,t=3,p=0$" + salt + "$" + key,
		"too many threads":  "$argon2id$v=19$m=65536,t=3,p=200$" + salt + "$" + key,
		"too little memory": "$argon2id$v=19$m=8,t=3,p=4$" + salt + "$" + key,
		"no salt":           "$argon2id$v=19$m=65536,t=3,p=4$$" + key,
		"no hash":           "$argon2id$v=19$m=65536,t=3,p=4$" + salt + "$",
		"a 4 KiB hash":      "$argon2id$v=19$m=65536,t=3,p=4$" + salt + "$" + base64.RawStdEncoding.EncodeToString(make([]byte, 4096)),
	}
	for name, hash := range cases {
		t.Run(name, func(t *testing.T) {
			// With every slot taken, a check that gets as far as hashing
			// would wait here rather than return.
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			holdSlots(t, argonConcurrent)

			ok, err := VerifyPassword(ctx, "anything", hash)
			if ok || err == nil {
				t.Fatalf("ok=%v err=%v, want a refusal", ok, err)
			}
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrBusy) {
				t.Fatalf("went on to hash with these parameters (%v)", err)
			}
		})
	}
}

// holdSlots occupies n of the places for a running hash until the test ends.
func holdSlots(t *testing.T, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		argonQueue <- struct{}{}
		argonRunning <- struct{}{}
	}
	t.Cleanup(func() {
		for i := 0; i < n; i++ {
			<-argonRunning
			<-argonQueue
		}
	})
}

// Each hash takes 64 MiB while it runs. However many are asked for at once,
// only argonConcurrent run; the others wait for a place.
func TestPasswordHashingWaitsForAPlace(t *testing.T) {
	// Every place is taken: all but one for the whole test, the last until
	// free is called.
	holdSlots(t, argonConcurrent-1)
	argonQueue <- struct{}{}
	argonRunning <- struct{}{}
	var once sync.Once
	free := func() {
		once.Do(func() {
			<-argonRunning
			<-argonQueue
		})
	}
	t.Cleanup(free)

	done := make(chan error, 1)
	go func() {
		_, err := HashPassword(context.Background(), "Correct-Horse-9")
		done <- err
	}()

	select {
	case err := <-done:
		t.Fatalf("hashed with every place taken (err=%v)", err)
	case <-time.After(300 * time.Millisecond):
	}

	free()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("HashPassword after a place came free: %v", err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("still waiting after a place came free")
	}
}

// Waiting has an end: a caller that has gone away stops waiting at once, and
// one that stays is told the server is busy rather than kept for ever.
func TestPasswordHashingGivesUpWaiting(t *testing.T) {
	holdSlots(t, argonConcurrent)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := HashPassword(ctx, "Correct-Horse-9"); !errors.Is(err, context.Canceled) {
		t.Errorf("caller gone: err=%v, want context.Canceled", err)
	}

	old := argonMaxWait
	argonMaxWait = 50 * time.Millisecond
	t.Cleanup(func() { argonMaxWait = old })

	start := time.Now()
	if _, err := HashPassword(context.Background(), "Correct-Horse-9"); !errors.Is(err, ErrBusy) {
		t.Errorf("after the longest wait: err=%v, want ErrBusy", err)
	}
	if ok, err := VerifyPassword(context.Background(), "Correct-Horse-9",
		"$argon2id$v=19$m=65536,t=3,p=4$MDEyMzQ1Njc4OWFiY2RlZg$"+base64.RawStdEncoding.EncodeToString(make([]byte, 32))); ok || !errors.Is(err, ErrBusy) {
		t.Errorf("verify after the longest wait: ok=%v err=%v, want ErrBusy", ok, err)
	}
	if err := FakeVerify(context.Background(), "Correct-Horse-9"); !errors.Is(err, ErrBusy) {
		t.Errorf("fake verify after the longest wait: err=%v, want ErrBusy", err)
	}
	if waited := time.Since(start); waited > 5*time.Second {
		t.Errorf("gave up after %s", waited)
	}
}

// Nor is there room to wait for ever more callers: with the queue full, the
// next one is turned away on the spot.
func TestPasswordHashingTurnsAwayPastTheQueue(t *testing.T) {
	holdSlots(t, argonConcurrent)
	for i := 0; i < argonMaxQueue; i++ {
		argonQueue <- struct{}{}
	}
	t.Cleanup(func() {
		for i := 0; i < argonMaxQueue; i++ {
			<-argonQueue
		}
	})

	start := time.Now()
	if _, err := HashPassword(context.Background(), "Correct-Horse-9"); !errors.Is(err, ErrBusy) {
		t.Fatalf("err=%v, want ErrBusy", err)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Errorf("waited %s for a queue that was full", waited)
	}
}
