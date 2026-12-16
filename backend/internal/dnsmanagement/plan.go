package dnsmanagement

import (
	"errors"
	"net/netip"
	"regexp"
	"sort"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/router"
)

var ErrInvalid = errors.New("invalid DNS settings")
var ErrConflict = errors.New("DNS configuration or preview changed")
var ErrUnavailable = errors.New("DNS provider unavailable or unauthorized")

var identifier = regexp.MustCompile(`^[0-9a-f]{32}$`)

func providerID(value string) bool { return identifier.MatchString(value) }

type Document struct {
	Enabled  bool     `json:"enabled"`
	ZoneID   string   `json:"zone_id"`
	ZoneName string   `json:"zone_name"`
	Records  []Record `json:"records"`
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
	doc.ZoneName = normalized(doc.ZoneName)
	if len(doc.Records) > 64 || doc.Records == nil {
		return ErrInvalid
	}
	if doc.ZoneID == "" && !doc.Enabled && len(doc.Records) == 0 {
		return nil
	}
	if !providerID(doc.ZoneID) || doc.ZoneName == "" || router.ValidatePolicyNames(doc.ZoneName, nil) != nil {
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
		if r.ID != "" || r.Comment != "" || r.Proxied != nil || r.Name == "" ||
			router.ValidatePolicyNames(parent, nil) != nil ||
			(parent != doc.ZoneName && !strings.HasSuffix(parent, "."+doc.ZoneName)) ||
			(r.TTL != 1 && (r.TTL < 60 || r.TTL > 86400)) || seen[key(*r)] {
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
			if srv || r.Data != nil || err != nil || ip.Is4In6() || (r.Type == "A") != ip.Is4() || !ip.IsGlobalUnicast() || ip.IsPrivate() {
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
	return nil
}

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

// A pre-staged empty ID may recover a create that reached the provider before
// the reply or SQLite update was lost. It requires the installation marker.
func owns(r Record, owned map[recordKey]string, marker string) bool {
	id, exists := owned[key(r)]
	return exists && r.Comment == marker && providerID(r.ID) && (id == "" || id == r.ID)
}

func plan(doc Document, records []Record, owned map[recordKey]string, marker string) []Operation {
	operations := []Operation{}
	desired := map[recordKey]bool{}
	observed := map[recordKey]bool{}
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
		if len(candidates) == 1 && candidates[0].Type == r.Type && owns(candidates[0], owned, marker) {
			current = &candidates[0]
			action = "update"
			if sameRecord(*current, r) {
				action = "match"
			}
		} else if len(candidates) > 0 {
			action = "conflict"
		}
		operations = append(operations, Operation{Action: action, Record: r, Current: current})
	}
	for _, r := range records {
		if _, known := owned[key(r)]; !known || desired[key(r)] {
			continue
		}
		action := "delete"
		if observed[key(r)] || !owns(r, owned, marker) {
			action = "conflict"
		}
		current := r
		operations = append(operations, Operation{Action: action, Record: Record{Name: r.Name, Type: r.Type}, Current: &current})
		observed[key(r)] = true
	}
	for k := range owned {
		if !desired[k] && !observed[k] {
			operations = append(operations, Operation{Action: "forget", Record: Record{Name: k.name, Type: k.kind}})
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
