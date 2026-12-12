package model

import (
	"net/http"
	"time"

	"github.com/differentialmanifold/jagent-harness/server/internal/idlehttp"
)

func NewHTTPClient(idle time.Duration, base *http.Client) *http.Client {
	return idlehttp.New(base, idle, idle)
}
func ConfiguredTimeout(client *http.Client) time.Duration {
	return idlehttp.Timeout(client)
}
