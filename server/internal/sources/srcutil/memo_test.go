package srcutil

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestMemo(t *testing.T) {
	m := NewMemo[int](time.Hour, 2)
	var calls atomic.Int32
	slow := func() (int, error) {
		calls.Add(1)
		time.Sleep(30 * time.Millisecond)
		return 7, nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 5; i++ { // concurrent calls for one key: one call
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, err := m.Do("a", slow); v != 7 || err != nil {
				t.Errorf("got %d %v", v, err)
			}
		}()
	}
	wg.Wait()
	m.Do("a", slow) // cached
	if calls.Load() != 1 {
		t.Fatalf("calls = %d", calls.Load())
	}
	if _, err := m.Do("e", func() (int, error) { return 0, errors.New("x") }); err == nil {
		t.Fatal("no error")
	}
	m.Do("e", func() (int, error) { calls.Add(1); return 1, nil }) // errors are not cached
	if calls.Load() != 2 {
		t.Fatalf("calls = %d", calls.Load())
	}
	m.Do("c", slow) // full: evicts the oldest
	if len(m.m) > 2 {
		t.Fatalf("size %d", len(m.m))
	}
	m.Forget("c")
	if _, ok := m.m["c"]; ok {
		t.Fatal("not forgotten")
	}
}
