package portmap

import "time"

// NewOn prepares a mapper on a network of the tests, which looks at it
// without waiting.
func NewOn(n Network, file string, logf func(string, ...any)) *Mapper {
	m := New(file, logf, func() {})
	m.net, m.every = n, 30*time.Millisecond
	return m
}

// Expire makes the renewal due.
func Expire(m *Mapper) { m.shift(func() { m.next = time.Time{} }) }

// Sleep makes the mapper believe that the computer slept.
func Sleep(m *Mapper) { m.shift(func() { m.awake = m.awake.Add(-time.Hour) }) }

func (m *Mapper) shift(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	f()
}
