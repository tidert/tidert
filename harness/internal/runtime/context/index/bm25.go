package index

import "math"

// Field weights of the keyword ranking. A word of the tool's name says far more about what the tool does than a word
// of its description, and a parameter name says least.
const (
	weightName        = 3.0
	weightAlias       = 3.0
	weightTag         = 2.0
	weightDescription = 1.0
	weightParam       = 0.5

	// bm25K1 and bm25B are the usual BM25 constants: how fast repeated matches stop adding, and how much a long
	// description is discounted.
	bm25K1 = 1.2
	bm25B  = 0.75

	// synonymWeight discounts a match found through a synonym rather than the word the agent wrote.
	synonymWeight = 0.8
)

// bm25Doc is one tool as the keyword ranking sees it: each stemmed word with the weight of the field it came from,
// and the weighted length used to discount long descriptions.
type bm25Doc struct {
	terms  map[string]float64
	length float64
}

func (d *bm25Doc) add(words []string, weight float64) {
	for _, w := range words {
		w = stem(w)
		if w == "" {
			continue
		}
		if _, seen := d.terms[w]; !seen {
			d.length += weight
		}
		if weight > d.terms[w] {
			d.terms[w] = weight
		}
	}
}

func (i *ToolIndex) addKeywordDoc(it *IndexedTool) {
	if i.docs == nil {
		i.docs = make(map[string]*bm25Doc)
		i.docFreq = make(map[string]int)
	}
	if old, ok := i.docs[it.FQN]; ok {
		for w := range old.terms {
			i.docFreq[w]--
		}
		i.totalLength -= old.length
	}
	d := &bm25Doc{terms: make(map[string]float64)}
	d.add(tokenizeWithCamel(it.Action), weightName)
	for _, a := range it.Aliases {
		d.add(tokenizeWithCamel(a), weightAlias)
	}
	for _, t := range it.Tags {
		d.add(tokenizeWithCamel(t), weightTag)
	}
	d.add(tokenizeWithCamel(it.Description), weightDescription)
	for _, p := range it.Params {
		d.add(tokenizeWithCamel(p.Name), weightParam)
	}
	for w := range d.terms {
		i.docFreq[w]++
	}
	i.totalLength += d.length
	i.docs[it.FQN] = d
}

// keywordScores ranks every tool against the query words with BM25: a rare word that appears in a tool's name counts
// most, a common word that appears only in a long description counts least.
func (i *ToolIndex) keywordScores(words []string) map[string]float64 {
	n := len(i.docs)
	if n == 0 || len(words) == 0 {
		return nil
	}
	avg := i.totalLength / float64(n)
	if avg <= 0 {
		avg = 1
	}
	weights := make(map[string]float64, len(words)*2)
	for _, raw := range words {
		for _, v := range i.synonyms.Expand(raw) {
			w := 1.0
			if v != raw {
				w = synonymWeight
			}
			s := stem(v)
			if w > weights[s] {
				weights[s] = w
			}
		}
	}
	scores := make(map[string]float64)
	for term, qw := range weights {
		df := i.docFreq[term]
		if df == 0 {
			continue
		}
		idf := math.Log(1 + (float64(n)-float64(df)+0.5)/(float64(df)+0.5))
		for fqn, d := range i.docs {
			tf := d.terms[term]
			if tf == 0 {
				continue
			}
			norm := tf * (bm25K1 + 1) / (tf + bm25K1*(1-bm25B+bm25B*d.length/avg))
			scores[fqn] += qw * idf * norm
		}
	}
	return scores
}

// stem folds the common English endings so "invoices", "invoicing" and "invoiced" meet "invoice". It is deliberately
// light: a wrong fold costs more than a missed one.
func stem(w string) string {
	for _, suf := range []string{"ings", "ing", "ies", "es", "ed", "s"} {
		if len(w)-len(suf) >= 3 && len(w) > len(suf) && w[len(w)-len(suf):] == suf {
			base := w[:len(w)-len(suf)]
			if suf == "ies" {
				return base + "y"
			}
			if suf == "es" && !endsWithSibilant(base) {
				return w[:len(w)-1]
			}
			return base
		}
	}
	return w
}

func endsWithSibilant(s string) bool {
	if len(s) == 0 {
		return false
	}
	switch s[len(s)-1] {
	case 's', 'x', 'z':
		return true
	case 'h':
		return len(s) > 1 && (s[len(s)-2] == 'c' || s[len(s)-2] == 's')
	}
	return false
}
