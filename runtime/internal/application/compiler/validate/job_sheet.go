package validate

import (
	"fmt"
	"slices"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/compiler/diagnostic"
	"github.com/tidert/tidert/runtime/internal/application/compiler/schema"
)

var jobQuestionTypes = []string{"text", "textarea", "select", "multiselect", "boolean", "number", "image", "file", "currency"}

func (v *validator) checkJobSheet() {
	id := v.def.App.Identity
	if id == nil {
		return
	}
	v.checkJobQuestions("app.identity.job_sheet", id.JobSheet)
	for loc, tr := range id.I18n {
		base := fmt.Sprintf("app.identity.i18n.%s.job_sheet", loc)
		v.checkJobQuestions(base, tr.JobSheet)
		for i, q := range tr.JobSheet {
			if !slices.ContainsFunc(id.JobSheet, func(d schema.JobQuestion) bool { return d.ID == q.ID }) {
				v.errf(diagnostic.CodeMissingRequired, fmt.Sprintf("%s.%d.id", base, i), "translated question %q has no default question with the same id", q.ID)
			}
		}
	}
}

func (v *validator) checkJobQuestions(base string, qs []schema.JobQuestion) {
	for i, q := range qs {
		path := fmt.Sprintf("%s.%d", base, i)
		if !identityHandleRe.MatchString(strings.ReplaceAll(q.ID, "_", "-")) {
			v.errf(diagnostic.CodeBadRegex, path+".id", "question id %q must be lowercase words joined by - or _, like \"payment_terms\"", q.ID)
		}
		if strings.TrimSpace(q.Label) == "" {
			v.errf(diagnostic.CodeMissingRequired, path+".label", "question %q needs a label", q.ID)
		}
		if q.Type != "" && !slices.Contains(jobQuestionTypes, q.Type) {
			v.errf(diagnostic.CodeBadEnum, path+".type", "question %q: type %q must be one of %s", q.ID, q.Type, strings.Join(jobQuestionTypes, ", "))
		}
		if (q.Type == "select" || q.Type == "multiselect") && len(q.Options) == 0 {
			v.errf(diagnostic.CodeMissingRequired, path+".options", "question %q is a %s and needs options", q.ID, q.Type)
		}
	}
	v.checkUniqueIDs(base, "id", len(qs), func(i int) string { return qs[i].ID })
}
