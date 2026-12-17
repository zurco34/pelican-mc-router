package dnsmanagement

import (
	"context"
	"encoding/xml"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"

	"github.com/zurco34/pelican-mc-router/internal/pelican"
)

const namecheapEndpoint = "https://api.namecheap.com"

type namecheap struct {
	readOnly
	api        remoteAPI
	credential Credential
}

func NamecheapFactory(policy pelican.TransportFactory) ProviderFactory {
	if policy == nil {
		return nil
	}
	return func(ctx context.Context, credential Credential) (Provider, error) {
		ip, err := netip.ParseAddr(credential.ClientIP)
		if err != nil || !ip.Is4() {
			return nil, ErrInvalid
		}
		api, err := pinnedAPI(ctx, policy, namecheapEndpoint)
		if err != nil {
			return nil, err
		}
		return namecheap{api: api, credential: credential}, nil
	}
}

type namecheapResponse struct {
	Status  string `xml:"Status,attr"`
	Domains []struct {
		Name    string `xml:"Name,attr"`
		OurDNS  bool   `xml:"IsOurDNS,attr"`
		Expired bool   `xml:"IsExpired,attr"`
	} `xml:"CommandResponse>DomainGetListResult>Domain"`
	Paging struct {
		Total    int `xml:"TotalItems"`
		Page     int `xml:"CurrentPage"`
		PageSize int `xml:"PageSize"`
	} `xml:"CommandResponse>Paging"`
	Zone struct {
		Name    string `xml:"Domain,attr"`
		OurDNS  bool   `xml:"IsUsingOurDNS,attr"`
		Records []struct {
			ID       string `xml:"HostId,attr"`
			Name     string `xml:"Name,attr"`
			Type     string `xml:"Type,attr"`
			Address  string `xml:"Address,attr"`
			TTL      int    `xml:"TTL,attr"`
			Priority uint16 `xml:"MXPref,attr"`
		} `xml:"host"`
	} `xml:"CommandResponse>DomainDNSGetHostsResult"`
}

func (n namecheap) get(ctx context.Context, command string, values url.Values) (namecheapResponse, error) {
	values.Set("Command", command)
	values.Set("ApiUser", n.credential.User)
	values.Set("UserName", n.credential.User)
	values.Set("ApiKey", n.credential.Token)
	values.Set("ClientIp", n.credential.ClientIP)
	var response namecheapResponse
	// The provider requires credentials in its query. Never report a URL,
	// response body or transport error from this endpoint.
	raw, _, err := n.api.send(ctx, http.MethodGet, "/xml.response?"+values.Encode(), nil, nil)
	if err != nil {
		return response, err
	}
	if xml.Unmarshal(raw, &response) != nil || response.Status != "OK" {
		return response, ErrUnavailable
	}
	return response, nil
}

func (n namecheap) Zones(ctx context.Context) ([]Zone, error) {
	zones := []Zone{}
	for page := 1; page <= 10; page++ {
		data, err := n.get(ctx, "namecheap.domains.getList", url.Values{"Page": {strconv.Itoa(page)}, "PageSize": {"100"}})
		if err != nil {
			return nil, err
		}
		if data.Paging.Page != page || data.Paging.Total < 0 || data.Paging.Total > maxProviderItems || data.Paging.PageSize <= 0 {
			return nil, ErrUnavailable
		}
		for _, d := range data.Domains {
			if d.OurDNS && !d.Expired {
				name := normalized(d.Name)
				zones = append(zones, Zone{ID: name, Name: name})
			}
		}
		if page*data.Paging.PageSize >= data.Paging.Total {
			return zones, nil
		}
	}
	return nil, ErrUnavailable
}

func (n namecheap) Records(ctx context.Context, zone Zone) ([]Record, error) {
	if err := checkNamedZone(zone); err != nil {
		return nil, err
	}
	sld, tld, ok := strings.Cut(zone.ID, ".")
	if !ok || sld == "" || tld == "" {
		return nil, ErrInvalid
	}
	data, err := n.get(ctx, "namecheap.domains.dns.getHosts", url.Values{"SLD": {sld}, "TLD": {tld}})
	if err != nil {
		return nil, err
	}
	if normalized(data.Zone.Name) != zone.Name || !data.Zone.OurDNS || len(data.Zone.Records) > maxProviderItems {
		return nil, ErrUnavailable
	}
	records := make([]Record, 0, len(data.Zone.Records))
	for _, item := range data.Zone.Records {
		name, err := listedName(zone.Name, item.Name)
		if err != nil {
			return nil, err
		}
		content := item.Address
		if item.Type == "SRV" && len(strings.Fields(content)) == 3 {
			content = strconv.Itoa(int(item.Priority)) + " " + content
		}
		record, err := rrRecord(name, item.Type, item.ID, content, item.TTL)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	return records, nil
}
