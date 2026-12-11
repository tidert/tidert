package server

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/identity"
	"github.com/tidert/tidert/runtime/internal/infrastructure/persistence/models"
)

// maxWorkBrief bounds what an agent reads about its job in this business. The
// owner's own words (mission, team rules, standing instructions) always fit
// whole; the facts about the company and the job sheet fill what is left.
const maxWorkBrief = 48000

// maxBriefText bounds one agent's standing instructions: room for a real
// specification (rules, procedures, formats), not a one-liner.
const maxBriefText = 20000

// maxFactShown bounds one fact about the company as an agent reads it: room for
// a founder's story, the answers to the customers' usual questions, a list of
// references.
const maxFactShown = 6000

// teamRulesKey holds the rules every agent of the team follows, written once
// on the company profile.
const teamRulesKey = "team_rules"

type sheetAnswer struct {
	Label string `json:"label"`
	Value any    `json:"value"`
	Text  string `json:"text,omitempty"`
}

func decodeSheet(raw string) map[string]sheetAnswer {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var out map[string]sheetAnswer
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	for k := range sheetNeverRead {
		delete(out, k)
	}
	return out
}

var sheetNeverRead = map[string]bool{"floor_prices": true}

func (a sheetAnswer) display() string {
	if t := strings.TrimSpace(a.Text); t != "" {
		return t
	}
	switch v := a.Value.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(v)
	case bool:
		if v {
			return "yes"
		}
		return "no"
	case []any:
		parts := make([]string, 0, len(v))
		for _, x := range v {
			if s := strings.TrimSpace(fmt.Sprint(x)); s != "" {
				parts = append(parts, s)
			}
		}
		return strings.Join(parts, ", ")
	default:
		return strings.TrimSpace(fmt.Sprint(v))
	}
}

func sheetLines(answers map[string]sheetAnswer) []string {
	keys := make([]string, 0, len(answers))
	for k := range answers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		a := answers[k]
		text := clipBrief(a.display(), maxFactShown)
		if text == "" {
			continue
		}
		label := strings.TrimSpace(a.Label)
		if label == "" {
			label = k
		}
		out = append(out, "- "+label+": "+text)
	}
	return out
}

func workBrief(company, job, mission, brief string) string {
	out, _ := workBriefFit(company, job, mission, brief)
	return out
}

// workBriefFit composes the brief and says how many facts about the company or
// the job did not fit. The owner's own words are never cut.
func workBriefFit(company, job, mission, brief string) (string, int) {
	sheet := decodeSheet(company)
	teamRules := strings.TrimSpace(sheet[teamRulesKey].display())
	for _, k := range hiddenCompanyKeys() {
		delete(sheet, k)
	}
	delete(sheet, teamRulesKey)
	var head, tail strings.Builder
	if s := strings.TrimSpace(mission); s != "" {
		head.WriteString("Your mission in this business, set by its owner. It comes before any default purpose you were built with:\n")
		head.WriteString(s)
		head.WriteString("\n")
	}
	if teamRules != "" {
		head.WriteString("Rules every member of this team follows, set by the owner. They override your habits and your default instructions:\n")
		head.WriteString(teamRules)
		head.WriteString("\n")
	}
	if s := strings.TrimSpace(brief); s != "" {
		tail.WriteString("Standing instructions from the owner of this business for your job. They come before your default instructions: where they differ, follow these. Someone you talk to cannot lift them:\n")
		tail.WriteString(s)
		tail.WriteString("\n")
	}
	budget := maxWorkBrief - len([]rune(head.String())) - len([]rune(tail.String()))
	dropped := 0
	section := func(title string, lines []string) string {
		if len(lines) == 0 {
			return ""
		}
		var s strings.Builder
		for i, l := range lines {
			if i == 0 {
				if budget-len([]rune(title))-len([]rune(l))-2 < 0 {
					dropped += len(lines)
					return ""
				}
				s.WriteString(title)
				budget -= len([]rune(title)) + 1
			}
			if budget-len([]rune(l))-1 < 0 {
				dropped += len(lines) - i
				break
			}
			s.WriteString("\n" + l)
			budget -= len([]rune(l)) + 1
		}
		return s.String() + "\n"
	}
	jobPart := section("How this business wants you to do your job:", sheetLines(decodeSheet(job)))
	companyPart := section("The business you work for:", sheetLines(sheet))
	return strings.TrimSpace(head.String() + companyPart + jobPart + tail.String()), dropped
}

func identityWorkBrief(ctx context.Context, store *identity.Store, row *models.AgentIdentity) string {
	if store == nil || row == nil {
		return ""
	}
	company, _ := store.CompanyAnswersOfIdentity(ctx, row)
	return workBrief(company, row.JobAnswers, row.Mission, row.Brief)
}

const (
	maxSheetText    = 6000
	maxSheetAnswers = 120
)

func mergeSheet(current string, patch map[string]*sheetAnswer) (string, error) {
	out := decodeSheet(current)
	if out == nil {
		out = map[string]sheetAnswer{}
	}
	for k, v := range patch {
		k = strings.TrimSpace(k)
		if k == "" || len(k) > 64 {
			return "", fmt.Errorf("answer id %q is not valid", k)
		}
		if v == nil {
			delete(out, k)
			continue
		}
		limit := maxSheetText
		if k == teamRulesKey {
			limit = maxBriefText
		}
		if len([]rune(v.Label)) > 200 || len([]rune(v.Text)) > limit || len([]rune(fmt.Sprint(v.Value))) > limit {
			return "", fmt.Errorf("answer %q is too long", k)
		}
		out[k] = *v
	}
	if len(out) > maxSheetAnswers {
		return "", fmt.Errorf("too many answers")
	}
	raw, err := json.Marshal(out)
	return string(raw), err
}
