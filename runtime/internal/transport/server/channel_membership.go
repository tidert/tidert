package server

type membershipChange struct {
	Handle string `json:"handle"`
	Name   string `json:"name,omitempty"`
}
