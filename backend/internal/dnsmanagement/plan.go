package dnsmanagement

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

var ErrInvalid = errors.New("invalid DNS settings")
var ErrConflict = errors.New("DNS configuration or preview changed")
var ErrUnavailable = errors.New("DNS provider unavailable or unauthorized")

var identifier = regexp.MustCompile(`^[0-9a-f]{32}$`)

func providerID(value string) bool { return identifier.MatchString(value) }

func providerName(name string) string {
	if name == "" {
		return Cloudflare
	}
	return name
}

func validProvider(name string) bool { _, ok := capability(name); return ok }

func validID(provider, value string) bool {
	switch provider {
	case Cloudflare, Domeneshop:
		return recordID(provider, value)
	case Hetzner, GoogleDNS:
		return domeneshopID(value)
	case Route53:
		return safePathID.MatchString(value)
	default:
		return checkNamedZone(Zone{ID: value, Name: value}) == nil
	}
}

const defaultRecordLimit = 64
const maxRecordLimit = 256

type Document struct {
	RecordLimit int         `json:"record_limit,omitempty"`
	Default     bool        `json:"default_domain,omitempty"`
	Automation  *Automation `json:"automation,omitempty"`
	Scope       string      `json:"scope,omitempty"`
	Account     string      `json:"account,omitempty"`
	Provider    string      `json:"provider,omitempty"`
	Enabled     bool        `json:"enabled"`
	ZoneID      string      `json:"zone_id"`
	ZoneName    string      `json:"zone_name"`
	Records     []Record    `json:"records"`
}

type Operation struct {
	Action  string  `json:"action"`
	Record  Record  `json:"record"`
	Current *Record `json:"current,omitempty"`
}

type recordKey struct{ name, kind string }

func key(record Record) recordKey { return recordKey{record.Name, record.Type} }
func normalized(name string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(name)), ".")
}

func validDocument(doc *Document) error {
	doc.Provider = providerName(doc.Provider)
	doc.ZoneName = normalized(doc.ZoneName)
	abilities, known := capability(doc.Provider)
	if !known || !validScope(doc.Scope) || !validScope(doc.Account) || doc.RecordLimit < 0 || doc.RecordLimit > maxRecordLimit || len(doc.Records) > doc.recordLimit() || doc.Records == nil || (!abilities.Writable && (doc.Enabled || doc.Automation != nil)) {
		return ErrInvalid
	}
	if doc.ZoneID == "" && !doc.Enabled && len(doc.Records) == 0 && !doc.Default && doc.Automation == nil {
		return nil
	}
	if !validID(doc.Provider, doc.ZoneID) || doc.ZoneName == "" || router.ValidatePolicyNames(doc.ZoneName, nil) != nil {
		return ErrInvalid
	}
	seen := map[recordKey]bool{}
	names := map[string]string{}
	for i := range doc.Records {
		r := &doc.Records[i]
		r.Name = normalized(r.Name)
		parent, srv := strings.CutPrefix(r.Name, "_minecraft._tcp.")
		if !srv {
			parent = r.Name
		}
		if !slices.Contains(abilities.Types, r.Type) || r.ID != "" || r.Comment != "" || r.Proxied != nil || r.Name == "" ||
			router.ValidatePolicyNames(parent, nil) != nil ||
			(parent != doc.ZoneName && !strings.HasSuffix(parent, "."+doc.ZoneName)) ||
			!validTTL(doc.Provider, r.TTL) || seen[key(*r)] {
			return ErrInvalid
		}
		seen[key(*r)] = true
		if previous := names[r.Name]; previous != "" && (r.Type == "CNAME" || previous == "CNAME") {
			return ErrInvalid
		}
		names[r.Name] = r.Type
		switch r.Type {
		case "A", "AAAA":
			ip, err := netip.ParseAddr(r.Content)
			if srv || r.Data != nil || err != nil || !safePublicIP(r.Content, r.Type == "A") {
				return ErrInvalid
			}
			r.Content = ip.String()
		case "CNAME":
			r.Content = normalized(r.Content)
			if srv || r.Data != nil || r.Content == "" || r.Content == r.Name || router.ValidatePolicyNames(r.Content, nil) != nil {
				return ErrInvalid
			}
		case "SRV":
			if !srv || r.Content != "" || r.Data == nil || r.Data.Port == 0 {
				return ErrInvalid
			}
			value := *r.Data
			value.Target = normalized(value.Target)
			if value.Target == "" || router.ValidatePolicyNames(value.Target, nil) != nil {
				return ErrInvalid
			}
			r.Data = &value
		default:
			return ErrInvalid
		}
	}
	sort.Slice(doc.Records, func(i, j int) bool {
		a, b := doc.Records[i], doc.Records[j]
		if a.Name == b.Name {
			return a.Type < b.Type
		}
		return a.Name < b.Name
	})
	return validateAutomation(doc)
}

func (d Document) recordLimit() int {
	if d.RecordLimit == 0 {
		return defaultRecordLimit
	}
	return d.RecordLimit
}

func validTTL(provider string, ttl int) bool { return ttlPolicy(provider).valid(ttl) }

func sameRecord(a, b Record) bool {
	if a.Name != b.Name || a.Type != b.Type || a.TTL != b.TTL || (a.Proxied != nil && *a.Proxied) {
		return false
	}
	if a.Type == "SRV" {
		if a.Data == nil || b.Data == nil {
			return false
		}
		left, right := *a.Data, *b.Data
		left.Target, right.Target = normalized(left.Target), normalized(right.Target)
		return left == right
	}
	return normalized(a.Content) == normalized(b.Content)
}

type ownedRecord struct{ id, fingerprint string }

func recordFingerprint(record Record) string {
	record.ID, record.Comment, record.Proxied = "", "", nil
	raw, _ := json.Marshal(record)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func owns(provider string, r Record, ownership ownedRecord, marker string) bool {
	if r.protected || provider == AzureDNS && (marker == "" || r.Comment != marker || r.version == "") {
		return false
	}
	if provider != Cloudflare {
		return recordID(provider, r.ID) && ownership.id == r.ID && ownership.fingerprint == recordFingerprint(r)
	}
	// Only Cloudflare has a marker that can recover the ID after a lost create reply.
	return r.Comment == marker && providerID(r.ID) && (ownership.id == "" || ownership.id == r.ID)
}

func plan(doc Document, records []Record, owned map[recordKey]ownedRecord, marker string) []Operation {
	operations := []Operation{}
	desired := map[recordKey]bool{}
	observed := map[recordKey]bool{}
	byID := map[string]recordKey{}
	if doc.Provider != Cloudflare {
		for _, r := range records {
			byID[r.ID] = key(r)
		}
	}
	moved := func(k recordKey, entry ownedRecord) bool {
		actual, exists := byID[entry.id]
		return exists && actual != k
	}
	for _, r := range doc.Records {
		desired[key(r)] = true
		var candidates []Record
		for _, current := range records {
			if current.Name != r.Name {
				continue
			}
			if current.Type == r.Type || (r.Type == "CNAME" || current.Type == "CNAME") {
				candidates = append(candidates, current)
			}
		}
		action := "create"
		var current *Record
		entry, tracked := owned[key(r)]
		if tracked && len(candidates) == 1 && candidates[0].Type == r.Type && owns(doc.Provider, candidates[0], entry, marker) {
			current = &candidates[0]
			action = "update"
			if sameRecord(*current, r) {
				action = "match"
			}
		} else if len(candidates) > 0 || doc.Provider != Cloudflare && tracked && (entry.id == "" || moved(key(r), entry)) {
			action = "conflict"
			if len(candidates) > 0 {
				current = &candidates[0]
			}
		}
		operations = append(operations, Operation{Action: action, Record: r, Current: current})
	}
	for _, r := range records {
		entry, known := owned[key(r)]
		if !known || desired[key(r)] {
			continue
		}
		action := "delete"
		if observed[key(r)] || !owns(doc.Provider, r, entry, marker) {
			action = "conflict"
		}
		current := r
		operations = append(operations, Operation{Action: action, Record: Record{Name: r.Name, Type: r.Type}, Current: &current})
		observed[key(r)] = true
	}
	for k, entry := range owned {
		if !desired[k] && !observed[k] {
			action := "forget"
			if moved(k, entry) {
				action = "conflict"
			}
			operations = append(operations, Operation{Action: action, Record: Record{Name: k.name, Type: k.kind}})
		}
	}
	sort.Slice(operations, func(i, j int) bool {
		a, b := operations[i].Record, operations[j].Record
		if a.Name == b.Name {
			return a.Type < b.Type
		}
		return a.Name < b.Name
	})
	return operations
}
