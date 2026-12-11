package lru

import (
	"sync"
	"testing"
)

func TestEvictsLeastRecentlyUsed(t *testing.T) {
	c := New[string, int](2)
	c.Add("a", 1)
	c.Add("b", 2)
	if v, ok := c.Get("a"); !ok || v != 1 {
		t.Fatalf("a: %v %v", v, ok)
	}
	c.Add("c", 3) // b is the one used longest ago
	if _, ok := c.Get("b"); ok {
		t.Fatal("b not evicted")
	}
	if v, _ := c.Get("a"); v != 1 {
		t.Fatal("a evicted")
	}
	c.Add("a", 4)
	if v, _ := c.Get("a"); v != 4 || c.Len() != 2 {
		t.Fatalf("update: %v, len %d", v, c.Len())
	}
}

func TestConcurrent(t *testing.T) {
	c := New[int, int](8)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 1000; i++ {
				c.Add(i%20, i)
				c.Get(i % 13)
			}
		}()
	}
	wg.Wait()
	if c.Len() != 8 {
		t.Fatalf("len %d", c.Len())
	}
}
