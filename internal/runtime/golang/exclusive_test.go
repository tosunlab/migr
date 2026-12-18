package golang

import (
	"testing"
	"time"
)

func TestOneBuildDirectoryIsBuiltByOneSessionAtATime(t *testing.T) {
	store := cacheIn(t.TempDir(), "migrations")

	release := store.exclusive()

	entered := make(chan struct{})

	go func() {
		defer close(entered)

		store.exclusive()()
	}()

	select {
	case <-entered:
		t.Fatal("a second session entered the build directory while the first still held it, so one " +
			"could truncate the runner's source while the other's go build reads it")
	case <-time.After(50 * time.Millisecond):
	}

	release()

	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the second session never entered after the first released the directory")
	}

	if other := cacheIn(t.TempDir(), "migrations"); other.dir != store.dir {
		other.exclusive()()
	}
}
