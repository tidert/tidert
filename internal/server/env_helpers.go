package server

import (
	"os"
	"strconv"
	"strings"
)

func envFloat(name string, def float64) float64 {
	if v, err := strconv.ParseFloat(strings.TrimSpace(os.Getenv(name)), 64); err == nil && v > 0 && v <= 1 {
		return v
	}
	return def
}
