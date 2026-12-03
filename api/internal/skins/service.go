// Package skins creates avatars from public Minecraft Java skin textures.
package skins

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

const (
	upstreamTimeout    = 4 * time.Second
	freshDuration      = 6 * time.Hour
	staleDuration      = 48 * time.Hour
	missingDuration    = 15 * time.Minute
	retryDuration      = 30 * time.Second
	maxCacheEntries    = 1024
	maxConcurrentLoads = 8
)

var (
	ErrInvalidUsername = errors.New("Minecraft username must contain 3 to 16 Latin letters, digits or underscores")
	usernamePattern    = regexp.MustCompile(`^[a-zA-Z0-9_]{3,16}$`)
)

// NormalizeUsername validates a user-entered nickname and preserves its display case.
func NormalizeUsername(username string) (string, error) {
	username = strings.TrimSpace(username)
	if !usernamePattern.MatchString(username) {
		return "", ErrInvalidUsername
	}
	return username, nil
}

type Avatar struct {
	PNG      []byte
	Fallback bool
}

type cacheEntry struct {
	key        string
	avatar     Avatar
	retryAt    time.Time
	staleUntil time.Time
}

type loadCall struct {
	done   chan struct{}
	avatar Avatar
}

type Service struct {
	client   *http.Client
	now      func() time.Time
	fallback Avatar

	mu      sync.Mutex
	entries map[string]*list.Element
	recent  list.List
	pending map[string]*loadCall
}

func NewService() *Service {
	client := &http.Client{
		Transport: &http.Transport{
			ForceAttemptHTTP2:      true,
			MaxResponseHeaderBytes: 16 << 10,
			MaxIdleConnsPerHost:    4,
			IdleConnTimeout:        90 * time.Second,
		},
		Timeout: upstreamTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return newService(client, time.Now)
}

func newService(client *http.Client, now func() time.Time) *Service {
	return &Service{
		client:   client,
		now:      now,
		fallback: Avatar{PNG: fallbackPNG(), Fallback: true},
		entries:  make(map[string]*list.Element),
		pending:  make(map[string]*loadCall),
	}
}

// Avatar returns a cached or freshly fetched face. If the skin source is
// unavailable, it can reuse an earlier face or return the built-in placeholder.
func (s *Service) Avatar(ctx context.Context, username string) (Avatar, error) {
	username, err := NormalizeUsername(username)
	if err != nil {
		return Avatar{}, err
	}
	if err := ctx.Err(); err != nil {
		return Avatar{}, err
	}

	avatar, pending := s.getOrStart(strings.ToLower(username))
	if pending != nil {
		select {
		case <-ctx.Done():
			return Avatar{}, ctx.Err()
		case <-pending.done:
			avatar = pending.avatar
		}
	}
	avatar.PNG = bytes.Clone(avatar.PNG)
	return avatar, nil
}

func (s *Service) getOrStart(key string) (Avatar, *loadCall) {
	s.mu.Lock()
	defer s.mu.Unlock()

	previous := cacheEntry{key: key, avatar: s.fallback}
	if elem := s.entries[key]; elem != nil {
		s.recent.MoveToFront(elem)
		cached := elem.Value.(cacheEntry)
		now := s.now()
		if now.Before(cached.retryAt) {
			return cached.avatar, nil
		}
		if now.Before(cached.staleUntil) {
			previous = cached
		}
	}
	if pending := s.pending[key]; pending != nil {
		return Avatar{}, pending
	}
	if len(s.pending) >= maxConcurrentLoads {
		return previous.avatar, nil
	}
	pending := &loadCall{done: make(chan struct{})}
	s.pending[key] = pending
	go s.load(previous, pending)
	return Avatar{}, pending
}

func (s *Service) load(previous cacheEntry, pending *loadCall) {
	// Requests sharing a lookup can cancel their waits independently.
	ctx, cancel := context.WithTimeout(context.Background(), upstreamTimeout)
	raw, err := fetchAvatar(ctx, s.client, previous.key)
	cancel()

	now := s.now()
	entry := cacheEntry{key: previous.key, avatar: s.fallback, retryAt: now.Add(retryDuration)}
	switch {
	case err == nil:
		entry.avatar = Avatar{PNG: raw}
		entry.retryAt = now.Add(freshDuration)
		entry.staleUntil = now.Add(staleDuration)
	case errors.Is(err, errNoSkin):
		entry.retryAt = now.Add(missingDuration)
	case now.Before(previous.staleUntil):
		entry.avatar = previous.avatar
		entry.staleUntil = previous.staleUntil
		if entry.staleUntil.Before(entry.retryAt) {
			entry.retryAt = entry.staleUntil
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.store(entry)
	delete(s.pending, entry.key)
	pending.avatar = entry.avatar
	close(pending.done)
}

func (s *Service) store(entry cacheEntry) {
	if elem := s.entries[entry.key]; elem != nil {
		elem.Value = entry
		s.recent.MoveToFront(elem)
		return
	}
	s.entries[entry.key] = s.recent.PushFront(entry)
	if len(s.entries) > maxCacheEntries {
		oldest := s.recent.Back()
		delete(s.entries, oldest.Value.(cacheEntry).key)
		s.recent.Remove(oldest)
	}
}
