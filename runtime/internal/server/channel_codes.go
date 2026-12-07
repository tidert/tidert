package server

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"strings"
	"time"
)

const (
	channelOrange  = "orange"
	localCodeLen   = 6
	localCodeTTL   = 10 * time.Minute
	orangeTokenPad = time.Minute
)

func newLocalCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%0*d", localCodeLen, n.Int64()), nil
}

func templatesLocale(userID string) string {
	l := strings.ToLower(UserLocale(userID))
	if len(l) >= 2 {
		return l[:2]
	}
	return "fr"
}
