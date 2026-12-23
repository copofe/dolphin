package secure

import (
	"bytes"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestConcurrentKeyCreationAndBinding(t *testing.T) {
	path := filepath.Join(t.TempDir(), "key")
	t.Setenv("TEST_DOLPHIN_SECRET_ENV", "")
	var wg sync.WaitGroup
	keys := make(chan []byte, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			k, err := MasterKey("TEST_DOLPHIN_SECRET_ENV", path, false)
			if err != nil {
				t.Error(err)
				return
			}
			keys <- k
		}()
	}
	wg.Wait()
	close(keys)
	master, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for k := range keys {
		if !bytes.Equal(k, master) {
			t.Fatal("racing master keys")
		}
	}
	k, err := New(master)
	if err != nil {
		t.Fatal(err)
	}
	secret := k.Seal("one", "private")
	if raw, err := k.Open("one", secret); err != nil || raw != "private" {
		t.Fatal(err)
	}
	if _, err := k.Open("two", secret); err == nil {
		t.Fatal("credential substitution")
	}
	if _, err := MasterKey("TEST_DOLPHIN_SECRET_ENV", path, true); err == nil {
		t.Fatal("production used development key")
	}
}
