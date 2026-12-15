package pelican

import (
	"net/http"
	"strings"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/retry"
)

const defaultTimeout = 30 * time.Second

type Client struct {
	cfg        Config
	httpClient *http.Client
	retry      retry.Config
}

// NewClient creates a new Pelican Application API client.
func NewClient(cfg Config) (*Client, error) {
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	cfg.APIKey = strings.TrimSpace(cfg.APIKey)

	if !ValidEndpoint(cfg.BaseURL) {
		return nil, ErrInvalidBaseURL
	}

	if cfg.APIKey == "" {
		return nil, ErrMissingAPIKey
	}

	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}

	httpClient := &http.Client{
		Timeout: timeout,
		// Never forward the bearer credential to a redirected endpoint, even
		// when the legacy deployment has no destination policy configured.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	if cfg.Transport != nil {
		httpClient.Transport = cfg.Transport
	}
	return &Client{
		cfg:        cfg,
		httpClient: httpClient,
		retry:      cfg.Retry,
	}, nil
}
