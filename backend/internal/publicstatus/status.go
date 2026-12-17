// Package publicstatus builds a strictly public projection of selected servers.
package publicstatus

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rs/zerolog/log"
	"github.com/zurco34/pelican-mc-router/internal/router"
)

var ErrInvalid = errors.New("invalid public status settings")
var ErrConflict = errors.New("public status configuration changed")

// Server-supplied text can contain private hostnames, topology or arbitrary
// messages. Only a Minecraft version token belongs in public output.
var minecraftVersion = regexp.MustCompile(`(?:^|[ \t(])([1-9][0-9]{0,2}\.[0-9]{1,3}(?:\.[0-9]{1,3})?(?:-(?:pre|rc)[0-9]{1,2})?|[0-9]{2}w[0-9]{2}[a-z])(?:$|[ \t)])`)

type Entry struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Name    string `json:"name"`
}

type Configuration struct {
	Enabled     bool    `json:"enabled"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	ShowPlayers bool    `json:"show_players"`
	ShowVersion bool    `json:"show_version"`
	Servers     []Entry `json:"servers"`
}

type Settings struct {
	Configuration
	Revision int64 `json:"revision"`
}

// Observation and Source are private. Renderers receive only the public Page.
type Observation struct {
	ID                  string
	Domains             []string
	State               string
	CheckedAt           time.Time
	Stale               bool
	Players, MaxPlayers *int
	Version             string
	UptimeSeconds       *int64
}

type Source func(context.Context, []Entry) ([]Observation, error)

type Server struct {
	Name                string
	Address             string
	State               string
	Players, MaxPlayers *int
	Version             string
	UptimeSeconds       *int64
}

type Page struct {
	Title, Description string
	Servers            []Server
	UpdatedAt          time.Time
}

type Service struct {
	db      *sql.DB
	source  Source
	change  sync.Mutex
	mu      sync.RWMutex
	page    Page
	enabled bool
}

func New(db *sql.DB, source Source) *Service { return &Service{db: db, source: source} }

func (s *Service) Settings(ctx context.Context) (Settings, error) {
	value := Settings{Configuration: Configuration{Servers: []Entry{}, Title: "Minecraft server status"}}
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT revision,configuration FROM public_status_configuration WHERE singleton=1`).Scan(&value.Revision, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return value, nil
	}
	if err != nil {
		return value, err
	}
	return value, json.Unmarshal([]byte(raw), &value.Configuration)
}

func safeText(value string, limit int) bool {
	return len(value) <= limit && strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) < 0
}

func publicHostname(value string) bool {
	if strings.ToLower(value) != value || !strings.Contains(value, ".") || router.ValidatePolicyNames(value, nil) != nil {
		return false
	}
	if _, err := netip.ParseAddr(value); err == nil {
		return false
	}
	for _, suffix := range []string{".local", ".localhost", ".internal", ".home.arpa", ".lan", ".onion"} {
		if strings.HasSuffix(value, suffix) {
			return false
		}
	}
	return true
}

func (s *Service) Save(ctx context.Context, value Settings) (Settings, error) {
	s.change.Lock()
	defer s.change.Unlock()
	if value.Revision < 0 || value.Servers == nil || len(value.Servers) > 32 || !safeText(value.Title, 80) || !safeText(value.Description, 240) || strings.TrimSpace(value.Title) == "" {
		return Settings{}, ErrInvalid
	}
	ids := map[string]bool{}
	domains := map[string]bool{}
	for _, entry := range value.Servers {
		if entry.ID == "" || len(entry.ID) > 128 || ids[entry.ID] || domains[entry.Address] ||
			!publicHostname(entry.Address) || !safeText(entry.Name, 100) || strings.TrimSpace(entry.Name) == "" {
			return Settings{}, ErrInvalid
		}
		ids[entry.ID] = true
		domains[entry.Address] = true
	}
	before, err := s.Settings(ctx)
	if err != nil {
		return Settings{}, err
	}
	if before.Revision != value.Revision {
		return Settings{}, ErrConflict
	}
	page := Page{Title: value.Title, Description: value.Description, Servers: []Server{}}
	if value.Enabled {
		observations, err := s.source(ctx, value.Servers)
		if err != nil {
			return Settings{}, err
		}
		page = project(value.Configuration, observations, time.Now())
		if len(page.Servers) != len(value.Servers) {
			return Settings{}, ErrInvalid
		}
	}
	raw, err := json.Marshal(value.Configuration)
	if err != nil {
		return Settings{}, err
	}
	value.Revision++
	// Readers cannot see the previous publication after disable commits.
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.db.ExecContext(ctx, `INSERT INTO public_status_configuration VALUES(1,?,?) ON CONFLICT(singleton) DO UPDATE SET revision=excluded.revision,configuration=excluded.configuration`, value.Revision, string(raw))
	if err != nil {
		return Settings{}, err
	}
	s.enabled, s.page = value.Enabled, page
	return value, nil
}

func project(cfg Configuration, observations []Observation, now time.Time) Page {
	page := Page{Title: cfg.Title, Description: cfg.Description, Servers: []Server{}, UpdatedAt: now.UTC()}
	byID := make(map[string]Observation, len(observations))
	for _, value := range observations {
		byID[value.ID] = value
	}
	for _, entry := range cfg.Servers {
		value, found := byID[entry.ID]
		if !found || !publicHostname(entry.Address) || !hasDomain(value.Domains, entry.Address) {
			continue
		}
		server := Server{Name: entry.Name, Address: entry.Address, State: "unknown"}
		if !value.Stale && !value.CheckedAt.IsZero() && !value.CheckedAt.After(now) {
			switch value.State {
			case "online":
				server.State = "online"
				if cfg.ShowPlayers {
					server.Players, server.MaxPlayers = value.Players, value.MaxPlayers
				}
				if cfg.ShowVersion && safeText(value.Version, 100) {
					if version := minecraftVersion.FindStringSubmatch(value.Version); len(version) > 0 {
						server.Version = version[1]
					}
				}
				server.UptimeSeconds = value.UptimeSeconds
			case "offline":
				server.State = "offline"
			}
		}
		page.Servers = append(page.Servers, server)
	}
	return page
}

func hasDomain(domains []string, want string) bool {
	for _, domain := range domains {
		if domain == want {
			return true
		}
	}
	return false
}

func (s *Service) Page(now time.Time) (Page, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.enabled {
		return Page{}, false
	}
	page := s.page
	page.Servers = append([]Server{}, page.Servers...)
	// A blocked refresh must not retain stale online claims indefinitely.
	if now.Sub(page.UpdatedAt) > 45*time.Second {
		for i, server := range page.Servers {
			page.Servers[i] = Server{Name: server.Name, Address: server.Address, State: "unknown"}
		}
	} else {
		for i := range page.Servers {
			server := &page.Servers[i]
			server.Players = copyValue(server.Players)
			server.MaxPlayers = copyValue(server.MaxPlayers)
			server.UptimeSeconds = copyValue(server.UptimeSeconds)
		}
	}
	return page, true
}

func copyValue[T any](value *T) *T {
	if value == nil {
		return nil
	}
	result := *value
	return &result
}

func (s *Service) Refresh(ctx context.Context) error {
	s.change.Lock()
	defer s.change.Unlock()
	settings, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	var page Page
	if settings.Enabled {
		observations, err := s.source(ctx, settings.Servers)
		if err != nil {
			return err
		}
		page = project(settings.Configuration, observations, time.Now())
	}
	s.mu.Lock()
	s.enabled, s.page = settings.Enabled, page
	s.mu.Unlock()
	return nil
}

func (s *Service) Serve(ctx context.Context) error {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		refresh, cancel := context.WithTimeout(ctx, 2*time.Second)
		if err := s.Refresh(refresh); err != nil && ctx.Err() == nil {
			log.Warn().Msg("public status view refresh unavailable")
		}
		cancel()
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
