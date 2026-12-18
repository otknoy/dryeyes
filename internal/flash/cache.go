package flash

import "slices"

const previewCacheCapacity = 1 + 2*prefetchDistance + 16

type previewCache struct {
	items map[string]decoded
	order []string
	size  int
	limit int
}

// get leaves recency unchanged. Only displaying a preview refreshes its recency.
func (c *previewCache) get(path string) (decoded, bool) {
	img, ok := c.items[path]
	return img, ok
}

func (c *previewCache) reset() {
	clear(c.items)
	c.order = nil
	c.size = 0
}

func (c *previewCache) setError(path string, err error) {
	img := c.items[path]
	img.err = err
	c.items[path] = img
}

func (c *previewCache) touch(path string) {
	if i := slices.Index(c.order, path); i >= 0 {
		c.order = append(slices.Delete(c.order, i, i+1), path)
	}
}

func (c *previewCache) store(img decoded, selected string) {
	size := img.bytes()
	if size > c.limit {
		return
	}

	if i := slices.Index(c.order, img.path); i >= 0 {
		c.remove(i)
	}

	for len(c.order) >= previewCacheCapacity || c.size > c.limit-size {
		evict := 0
		if len(c.order) > 1 && c.order[0] == selected {
			evict = 1
		}

		c.remove(evict)
	}

	if c.items == nil {
		c.items = make(map[string]decoded)
	}

	c.items[img.path] = img
	c.size += size
	c.order = append(c.order, img.path)
}

func (c *previewCache) remove(index int) {
	path := c.order[index]
	c.order = slices.Delete(c.order, index, index+1)
	c.size -= c.items[path].bytes()
	delete(c.items, path)
}
