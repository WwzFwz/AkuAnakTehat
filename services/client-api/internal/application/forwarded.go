package application

import "net/http"

// Forwarded is an Aggregator answer passed to the client as it is, for the ops routes.
type Forwarded struct {
	Status      int
	ContentType string
	Headers     http.Header
	Body        []byte
}
