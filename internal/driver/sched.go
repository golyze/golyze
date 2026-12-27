package driver

import (
	"container/heap"
	"sync"
)

// task is one node of the work graph: parsing a package, type-checking it,
// or running one analyzer on it.
type task struct {
	run      func()
	waiting  int // unfinished prerequisites
	next     []*task
	priority int
	index    int // in the ready heap
	// group, unless it is 0: no other task with the same one runs meanwhile.
	group int
}

func (t *task) after(prereqs ...*task) {
	for _, p := range prereqs {
		if p == nil {
			continue
		}
		p.next = append(p.next, t)
		t.waiting++
	}
}

// readyQueue pops the task with the highest priority first: work on long
// dependency chains starts early, so the chain does not end up alone at
// the end of the run.
type readyQueue []*task

func (q readyQueue) Len() int           { return len(q) }
func (q readyQueue) Less(i, j int) bool { return q[i].priority > q[j].priority }
func (q readyQueue) Swap(i, j int)      { q[i], q[j] = q[j], q[i]; q[i].index = i; q[j].index = j }
func (q *readyQueue) Push(x any)        { t := x.(*task); t.index = len(*q); *q = append(*q, t) }
func (q *readyQueue) Pop() any {
	old := *q
	t := old[len(old)-1]
	*q = old[:len(old)-1]
	return t
}

// also has t run f after what it runs already.
func (t *task) also(f func()) {
	first := t.run
	t.run = func() {
		first()
		f()
	}
}

// execute runs every task with at most procs at a time, each after its
// prerequisites and none beside another one of its group.
func execute(tasks []*task, procs int) {
	var mu sync.Mutex
	cond := sync.NewCond(&mu)
	q := &readyQueue{}
	remaining := len(tasks)
	busy := map[int]bool{}          // groups
	parked := map[int]*readyQueue{} // ready tasks of busy groups
	for _, t := range tasks {
		if t.waiting == 0 {
			heap.Push(q, t)
		}
	}
	var wg sync.WaitGroup
	for range procs {
		wg.Go(func() {
			mu.Lock()
			for {
				for q.Len() == 0 && remaining > 0 {
					cond.Wait()
				}
				if remaining == 0 {
					mu.Unlock()
					return
				}
				t := heap.Pop(q).(*task)
				if t.group != 0 {
					if busy[t.group] {
						if parked[t.group] == nil {
							parked[t.group] = &readyQueue{}
						}
						heap.Push(parked[t.group], t)
						continue
					}
					busy[t.group] = true
				}
				mu.Unlock()
				t.run()
				t.run = nil // it holds on to the package
				mu.Lock()
				remaining--
				if t.group != 0 {
					busy[t.group] = false
					if p := parked[t.group]; p != nil && p.Len() > 0 {
						heap.Push(q, heap.Pop(p))
					}
				}
				for _, n := range t.next {
					n.waiting--
					if n.waiting == 0 {
						heap.Push(q, n)
					}
				}
				t.next = nil
				cond.Broadcast()
			}
		})
	}
	wg.Wait()
}
