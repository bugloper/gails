// Package models holds the application's domain types. Until the ORM lands
// in Phase 2, todos live in an in-memory store.
package models

import (
	"cmp"
	"errors"
	"slices"
	"sync"
	"time"
)

// ErrNotFound is returned when a todo does not exist.
var ErrNotFound = errors.New("todo not found")

// Todo is a task.
type Todo struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Done      bool      `json:"done"`
	CreatedAt time.Time `json:"created_at"`
}

// Store is a concurrency-safe in-memory todo store.
type Store struct {
	mu    sync.RWMutex
	next  int64
	items map[int64]Todo
	now   func() time.Time
}

// NewStore returns an empty store.
func NewStore() *Store { return &Store{items: map[int64]Todo{}, now: time.Now} }

// Query selects todos.
type Query struct {
	Done    *bool
	OrderBy string // "id", "title" or "created_at"
	Desc    bool
	Offset  int
	Limit   int
}

// List returns one page of matching todos and the total number of matches.
func (s *Store) List(q Query) ([]Todo, int64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Todo
	for _, t := range s.items {
		if q.Done == nil || t.Done == *q.Done {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b Todo) int {
		var c int
		switch q.OrderBy {
		case "title":
			c = cmp.Compare(a.Title, b.Title)
		case "created_at":
			c = a.CreatedAt.Compare(b.CreatedAt)
		}
		if c == 0 {
			c = cmp.Compare(a.ID, b.ID)
		}
		if q.Desc {
			c = -c
		}
		return c
	})
	total := int64(len(out))
	start := min(q.Offset, len(out))
	end := len(out)
	if q.Limit > 0 {
		end = min(start+q.Limit, len(out))
	}
	return out[start:end], total
}

// Find returns a todo by ID.
func (s *Store) Find(id int64) (Todo, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.items[id]
	if !ok {
		return Todo{}, ErrNotFound
	}
	return t, nil
}

// Create stores a new todo and returns it with its ID and timestamp.
func (s *Store) Create(title string) Todo {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.next++
	t := Todo{ID: s.next, Title: title, CreatedAt: s.now().UTC()}
	s.items[t.ID] = t
	return t
}

// Update applies fn to a todo and stores the result.
func (s *Store) Update(id int64, fn func(*Todo)) (Todo, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.items[id]
	if !ok {
		return Todo{}, ErrNotFound
	}
	fn(&t)
	s.items[id] = t
	return t, nil
}

// Delete removes a todo.
func (s *Store) Delete(id int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.items[id]; !ok {
		return ErrNotFound
	}
	delete(s.items, id)
	return nil
}
