package store

import (
	"context"
	"maps"
	"sync"
)

// Mem is a store in memory, for tests and for running without a database.
type Mem struct {
	mu      sync.RWMutex
	stories map[memKey]map[Story][]byte
	markers map[uint32]marker
}

type memKey struct {
	user    uint32
	version int
}

type marker struct{ version, stories int }

func NewMem() *Mem {
	return &Mem{stories: map[memKey]map[Story][]byte{}, markers: map[uint32]marker{}}
}

func (m *Mem) PutStories(_ context.Context, user uint32, version int, stories map[Story][]byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.stories[memKey{user, version}] = maps.Clone(stories)
	return nil
}

func (m *Mem) Publish(_ context.Context, user uint32, version, stories int) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.markers[user] = marker{version, stories}
	return nil
}

func (m *Mem) Get(_ context.Context, user uint32) (Report, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	mk, ok := m.markers[user]
	if !ok {
		return Report{}, ErrNotPublished
	}
	got := m.stories[memKey{user, mk.version}]
	if len(got) != mk.stories {
		return Report{}, ErrIncomplete
	}
	return Report{Version: mk.version, Stories: maps.Clone(got)}, nil
}
