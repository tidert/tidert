package server

import (
	"strconv"
	"strings"
)

func parsePoint(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", true
	}
	parts := strings.Split(s, ",")
	if len(parts) != 2 {
		return "", false
	}
	lat, e1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	lon, e2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if e1 != nil || e2 != nil || lat < -90 || lat > 90 || lon < -180 || lon > 180 {
		return "", false
	}
	return strconv.FormatFloat(lat, 'f', 5, 64) + "," + strconv.FormatFloat(lon, 'f', 5, 64), true
}

func lonLat(point string) ([]float64, bool) {
	p, ok := parsePoint(point)
	if !ok || p == "" {
		return nil, false
	}
	parts := strings.Split(p, ",")
	lat, _ := strconv.ParseFloat(parts[0], 64)
	lon, _ := strconv.ParseFloat(parts[1], 64)
	return []float64{lon, lat}, true
}
