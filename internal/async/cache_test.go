package async

import (
	"errors"
	"strconv"
	"testing"
)

func TestNewCacheDefaultCapacity(t *testing.T) {
	for _, capacity := range []int{0, -3} {
		c := newCache[int](capacity)
		for i := 0; i <= defaultCacheSize; i++ {
			c.Put(strconv.Itoa(i), entry[int]{value: i})
		}
		if _, ok := c.Get("0"); ok {
			t.Errorf("capacity %d: oldest key was not evicted", capacity)
		}
		if _, ok := c.Get(strconv.Itoa(defaultCacheSize)); !ok {
			t.Errorf("capacity %d: newest key is missing from cache", capacity)
		}
	}

	c := newCache[int](3)
	for i := 0; i < 4; i++ {
		c.Put(strconv.Itoa(i), entry[int]{value: i})
	}
	if _, ok := c.Get("0"); ok {
		t.Error("capacity 3: oldest key was not evicted")
	}
	if _, ok := c.Get("3"); !ok {
		t.Error("capacity 3: newest key is missing from cache")
	}
}

func TestCacheGetMiss(t *testing.T) {
	c := newCache[int](2)
	got, ok := c.Get("missing")
	if ok {
		t.Fatal("Get(missing) hit")
	}
	if got.value != 0 || got.err != nil {
		t.Errorf("Get(missing) = %+v, want zero value", got)
	}

	c.Put("missing", entry[int]{value: 1})
	if got, ok := c.Get("missing"); !ok || got.value != 1 {
		t.Errorf("Get(missing) after Put = %+v, %v, want 1", got, ok)
	}
}

func TestCachePutGet(t *testing.T) {
	c := newCache[int](4)
	errBoom := errors.New("boom")
	c.Put("ok", entry[int]{value: 7})
	c.Put("bad", entry[int]{err: errBoom})

	got, ok := c.Get("ok")
	if !ok || got.value != 7 || got.err != nil {
		t.Errorf("Get(ok) = %+v, %v, want 7", got, ok)
	}
	got, ok = c.Get("bad")
	if !ok || got.value != 0 || got.err != errBoom {
		t.Errorf("Get(bad) = %+v, %v, want errBoom", got, ok)
	}
}

func TestCachePutExisting(t *testing.T) {
	c := newCache[int](2)
	c.Put("a", entry[int]{value: 1})
	c.Put("b", entry[int]{value: 2})
	c.Put("a", entry[int]{value: 3})

	if got, ok := c.Get("a"); !ok || got.value != 3 {
		t.Errorf("Get(a) = %+v, %v, want 3", got, ok)
	}

	// 更新 a 不应挤掉 b；此时 b 才是最久未使用的条目。
	c.Put("c", entry[int]{value: 4})
	if _, ok := c.Get("b"); ok {
		t.Error("b should be evicted after a was updated")
	}
	if _, ok := c.Get("a"); !ok {
		t.Error("a should not be evicted")
	}
	if _, ok := c.Get("c"); !ok {
		t.Error("c should not be evicted")
	}
}

func TestCacheEvictionOrder(t *testing.T) {
	c := newCache[int](3)
	c.Put("a", entry[int]{value: 1})
	c.Put("b", entry[int]{value: 2})
	c.Put("c", entry[int]{value: 3})

	// 访问 a 后，b 变成最久未使用的条目。
	c.Get("a")
	c.Put("d", entry[int]{value: 4})
	if _, ok := c.Get("b"); ok {
		t.Error("b should be evicted")
	}
	if _, ok := c.Get("a"); !ok {
		t.Error("a was accessed and should not be evicted")
	}

	// 此时 c 是最久未使用的条目。
	c.Put("e", entry[int]{value: 5})
	if _, ok := c.Get("c"); ok {
		t.Error("c should be evicted")
	}
	if _, ok := c.Get("d"); !ok {
		t.Error("d should not be evicted")
	}
}

func TestCacheCapacityOne(t *testing.T) {
	c := newCache[int](1)
	c.Put("a", entry[int]{value: 1})
	c.Put("b", entry[int]{value: 2})

	if _, ok := c.Get("a"); ok {
		t.Error("a should be evicted")
	}
	if got, ok := c.Get("b"); !ok || got.value != 2 {
		t.Errorf("Get(b) = %+v, %v, want 2", got, ok)
	}
}

func TestCacheClear(t *testing.T) {
	c := newCache[int](2)
	c.Put("a", entry[int]{value: 1})
	c.Put("b", entry[int]{value: 2})
	c.Clear()

	if _, ok := c.Get("a"); ok {
		t.Error("old key still hit after Clear")
	}

	// 清空后淘汰顺序应从新队列开始。
	c.Put("c", entry[int]{value: 3})
	c.Put("d", entry[int]{value: 4})
	c.Put("e", entry[int]{value: 5})
	if _, ok := c.Get("c"); ok {
		t.Error("c should be evicted")
	}
	if _, ok := c.Get("d"); !ok {
		t.Error("d should not be evicted")
	}
	if _, ok := c.Get("e"); !ok {
		t.Error("e should not be evicted")
	}
}
