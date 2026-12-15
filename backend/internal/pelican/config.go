package pelican

import (
	"net/http"
	"time"

	"github.com/zurco34/pelican-mc-router/internal/retry"
)

// Config contains the configuration for the Pelican API client.
type Config struct {
	Transport http.RoundTripper
	BaseURL   string
	APIKey    string

	Timeout time.Duration
	Retry   retry.Config
}
