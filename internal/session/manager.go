package session

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/codag-megalith/codag-cli/internal/api"
)

type Session struct {
	ID        string
	Service   string
	CreatedAt time.Time
	UpdatedAt time.Time
	Lines     []string
	Compact   *api.CompactResponse
	mu        sync.RWMutex
}

type Manager struct {
	sessions map[string]*Session
	mu       sync.RWMutex
}

var defaultManager = &Manager{
	sessions: make(map[string]*Session),
}

func DefaultManager() *Manager {
	return defaultManager
}

func (m *Manager) GetOrCreate(id, service string) *Session {
	m.mu.Lock()
	defer m.mu.Unlock()

	s, ok := m.sessions[id]
	if !ok {
		s = &Session{
			ID:        id,
			Service:   service,
			CreatedAt: time.Now(),
			UpdatedAt: time.Now(),
		}
		m.sessions[id] = s
	}
	return s
}

func (m *Manager) Get(id string) (*Session, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s, ok := m.sessions[id]
	return s, ok
}

func (m *Manager) List() []*Session {
	m.mu.RLock()
	defer m.mu.RUnlock()
	list := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		list = append(list, s)
	}
	return list
}

func (s *Session) AppendLines(lines []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Lines = append(s.Lines, lines...)
	s.UpdatedAt = time.Now()
}

func (s *Session) UpdateCompact(compact *api.CompactResponse) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Compact = compact
	s.UpdatedAt = time.Now()
}

func (s *Session) GetSnapshot() (*api.CompactResponse, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.Compact == nil {
		return nil, fmt.Errorf("no compact snapshot available yet for session %s", s.ID)
	}
	return s.Compact, nil
}
