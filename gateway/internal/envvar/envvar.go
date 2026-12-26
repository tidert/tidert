package envvar

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Reader struct{ errs []error }

func (r *Reader) Bool(key string) bool {
	switch v := strings.ToLower(strings.TrimSpace(os.Getenv(key))); v {
	case "", "0", "false", "off", "no":
		return false
	case "1", "true", "on", "yes":
		return true
	default:
		r.errs = append(r.errs, fmt.Errorf("%s must be 1 or 0 (or true/false, on/off, yes/no), not %q", key, os.Getenv(key)))
		return false
	}
}

func (r *Reader) Strict(key string) bool {
	switch v := strings.TrimSpace(os.Getenv(key)); v {
	case "", "0":
		return false
	case "1":
		return true
	default:
		r.errs = append(r.errs, fmt.Errorf("%s must be 1 or 0, not %q: it weakens the gateway's protection, so no other spelling is taken", key, os.Getenv(key)))
		return false
	}
}

func (r *Reader) Err() error { return errors.Join(r.errs...) }

func (r *Reader) Int(key string, fallback int) int {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s must be a whole number, not %q", key, os.Getenv(key)))
		return fallback
	}
	return n
}

func (r *Reader) Int64(key string, fallback int64) int64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s must be a whole number, not %q", key, os.Getenv(key)))
		return fallback
	}
	return n
}

func (r *Reader) Float(key string, fallback float64) float64 {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return fallback
	}
	n, err := strconv.ParseFloat(v, 64)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s must be a number, not %q", key, os.Getenv(key)))
		return fallback
	}
	return n
}

func (r *Reader) Seconds(key string, fallbackSec int) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return time.Duration(fallbackSec) * time.Second
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		r.errs = append(r.errs, fmt.Errorf("%s is a number of seconds, such as 30, not %q", key, os.Getenv(key)))
		return time.Duration(fallbackSec) * time.Second
	}
	return time.Duration(n) * time.Second
}

func (r *Reader) OneOf(key, fallback string, allowed ...string) string {
	v := strings.ToLower(strings.TrimSpace(os.Getenv(key)))
	if v == "" {
		return fallback
	}
	for _, a := range allowed {
		if v == a {
			return v
		}
	}
	r.errs = append(r.errs, fmt.Errorf("%s must be one of %s, not %q", key, strings.Join(allowed, ", "), os.Getenv(key)))
	return fallback
}
