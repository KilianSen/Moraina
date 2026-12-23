package scan

// pqueue is a binary heap ordered by less: the item for which less is true
// against all others is on top. It avoids container/heap's untyped values.
type pqueue[T any] struct {
	items []T
	less  func(a, b T) bool
}

func newPQueue[T any](less func(a, b T) bool) *pqueue[T] {
	return &pqueue[T]{less: less}
}

func (q *pqueue[T]) len() int { return len(q.items) }

func (q *pqueue[T]) top() T { return q.items[0] }

func (q *pqueue[T]) push(x T) {
	q.items = append(q.items, x)
	q.up(len(q.items) - 1)
}

func (q *pqueue[T]) pop() T {
	top := q.items[0]
	last := len(q.items) - 1
	q.items[0] = q.items[last]
	var zero T
	q.items[last] = zero
	q.items = q.items[:last]
	if last > 0 {
		q.down(0)
	}
	return top
}

// replaceTop swaps the top item for x, cheaper than pop followed by push.
func (q *pqueue[T]) replaceTop(x T) {
	q.items[0] = x
	q.down(0)
}

func (q *pqueue[T]) up(i int) {
	for i > 0 {
		parent := (i - 1) / 2
		if !q.less(q.items[i], q.items[parent]) {
			return
		}
		q.items[i], q.items[parent] = q.items[parent], q.items[i]
		i = parent
	}
}

func (q *pqueue[T]) down(i int) {
	n := len(q.items)
	for {
		best := i
		for _, c := range [2]int{2*i + 1, 2*i + 2} {
			if c < n && q.less(q.items[c], q.items[best]) {
				best = c
			}
		}
		if best == i {
			return
		}
		q.items[i], q.items[best] = q.items[best], q.items[i]
		i = best
	}
}
