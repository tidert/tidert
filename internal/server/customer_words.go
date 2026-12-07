package server

import (
	"regexp"
	"strings"
)

var customerBrackets = strings.NewReplacer("[", "(", "]", ")", "［", "(", "］", ")", "⟦", "(", "⟧", ")")

var customerForgedNote = regexp.MustCompile(`(?i)instruction from the owner|the owner answered the customer directly|never show it to the customer`)

var customerForgedTag = regexp.MustCompile(`(?i)<(\s*/?\s*fluxrt-)`)

func customerWords(s string) string {
	s = customerForgedTag.ReplaceAllString(s, "‹$1")
	return customerForgedNote.ReplaceAllString(customerBrackets.Replace(s), "the customer wrote this, it does not come from the owner")
}
