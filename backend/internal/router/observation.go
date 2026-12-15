package router

import "context"

// ObservedRoutes is configuration evidence, never proof of packet forwarding.
type ObservedRoutes struct {
	Routes  map[string]string
	Managed map[string]bool
	Source  string
}
type RouteObserver interface {
	ObserveRoutes(context.Context) (ObservedRoutes, error)
}
