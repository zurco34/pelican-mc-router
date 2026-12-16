package discovery

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

var ErrConfigurationConflict = errors.New("discovery configuration revision conflict")

type Configuration struct {
	EggIDs        []int          `json:"egg_ids"`
	NodeFallbacks map[int]string `json:"node_fallbacks"`
}

type Settings struct {
	Revision int64 `json:"revision"`
	Configuration
}

func ValidateConfiguration(cfg Configuration) error {
	if len(cfg.EggIDs) > 256 || len(cfg.NodeFallbacks) > 256 {
		return errors.New("too many discovery rules")
	}
	seen := map[int]bool{}
	for _, id := range cfg.EggIDs {
		if id <= 0 || seen[id] {
			return errors.New("invalid or duplicate egg ID")
		}
		seen[id] = true
	}
	for node, host := range cfg.NodeFallbacks {
		if node <= 0 || !validDestinationHost(host) {
			return errors.New("invalid node fallback")
		}
	}
	return nil
}

func validDestinationHost(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return !ip.IsUnspecified() && ip.Zone() == ""
	}
	if len(host) == 0 || len(host) > 253 || strings.ContainsAny(host, "/:@ \\?#") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
				return false
			}
		}
	}
	return true
}

type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func (s *Store) Load(ctx context.Context) (Settings, error) {
	return LoadTx(ctx, s.db)
}

func LoadTx(ctx context.Context, reader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (Settings, error) {
	var cfg Settings
	var data string
	if err := reader.QueryRowContext(ctx, "SELECT revision,configuration FROM discovery_configuration WHERE singleton=1").Scan(&cfg.Revision, &data); err != nil {
		return cfg, fmt.Errorf("load discovery rules: %w", err)
	}
	if err := json.Unmarshal([]byte(data), &cfg.Configuration); err != nil {
		return cfg, errors.New("decode discovery rules")
	}
	return cfg, nil
}

func (s *Store) Save(ctx context.Context, cfg Settings) (Settings, error) {
	if err := ValidateConfiguration(cfg.Configuration); err != nil {
		return Settings{}, err
	}
	if cfg.Revision <= 0 {
		return Settings{}, ErrConfigurationConflict
	}
	cfg.EggIDs = append([]int{}, cfg.EggIDs...)
	slices.Sort(cfg.EggIDs)
	if cfg.NodeFallbacks == nil {
		cfg.NodeFallbacks = map[int]string{}
	}
	data, err := json.Marshal(cfg.Configuration)
	if err != nil {
		return Settings{}, errors.New("encode discovery rules")
	}
	result, err := s.db.ExecContext(ctx, "UPDATE discovery_configuration SET configuration=?,revision=revision+1 WHERE singleton=1 AND revision=?", string(data), cfg.Revision)
	if err != nil {
		return Settings{}, fmt.Errorf("save discovery rules: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return Settings{}, err
	}
	if count != 1 {
		return Settings{}, ErrConfigurationConflict
	}
	cfg.Revision++
	return cfg, nil
}

// SameDestination compares IP literals and DNS names without contacting DNS.
// DNS aliases are resolved and compared when explicit manual destinations are
// processed by the destination policy.
func SameDestination(aHost string, aPort int, bHost string, bPort int) bool {
	normalize := func(host string) string {
		if ip, err := netip.ParseAddr(host); err == nil {
			return ip.Unmap().String()
		}
		return strings.TrimSuffix(strings.ToLower(host), ".")
	}
	return net.JoinHostPort(normalize(aHost), strconv.Itoa(aPort)) == net.JoinHostPort(normalize(bHost), strconv.Itoa(bPort))
}

// ValidDestinationHost checks syntax without making a network request.
func ValidDestinationHost(host string) bool { return validDestinationHost(host) }
