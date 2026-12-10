package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"github.com/fluxrt/fluxrt/runtime/internal/domain/tool"
	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/pageview"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

const (
	businessBudget      = 60 * time.Second
	businessWorkers     = 8
	businessPages       = 10
	businessPageChars   = 5000
	businessHomeChars   = 6000
	businessSocialChars = 600
	registerEndpoint    = "https://recherche-entreprises.api.gouv.fr/search"
)

type businessParams struct {
	URL     string `json:"url"`
	Name    string `json:"name"`
	City    string `json:"city"`
	Country string `json:"country"`
}

type businessPage struct {
	Kind    string `json:"kind"`
	URL     string `json:"url"`
	Title   string `json:"title,omitempty"`
	Content string `json:"content,omitempty"`
	Error   string `json:"error,omitempty"`
}

type businessSocial struct {
	Network     string `json:"network"`
	URL         string `json:"url"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

// pageKinds ranks the pages of a business site worth reading, by words found
// in the link's path or its text.
var pageKinds = []struct {
	kind  string
	words []string
}{
	{"about", []string{"a-propos", "apropos", "about", "qui-sommes", "qui sommes", "notre-histoire", "histoire", "story", "equipe", "team", "fondateur", "founder", "nous-connaitre", "entreprise", "agence", "cabinet"}},
	{"offer", []string{"services", "service", "prestation", "offre", "offer", "produit", "product", "solution", "expertise", "metier", "catalogue", "boutique", "shop", "menu", "carte", "soins"}},
	{"prices", []string{"tarif", "prix", "pricing", "price", "abonnement", "forfait", "devis", "plans"}},
	{"faq", []string{"faq", "questions", "aide", "help", "support"}},
	{"proof", []string{"reference", "client", "realisation", "portfolio", "projet", "temoignage", "testimonial", "avis", "review", "cas-", "case", "partenaire", "presse", "press"}},
	{"contact", []string{"contact", "nous-trouver", "acces", "horaires", "localisation", "rendez-vous", "rdv"}},
	{"legal", []string{"mentions", "legal", "cgv", "cgu", "conditions", "imprint", "impressum"}},
}

var socialHosts = map[string]string{
	"facebook.com": "facebook", "fb.com": "facebook", "instagram.com": "instagram", "linkedin.com": "linkedin",
	"tiktok.com": "tiktok", "youtube.com": "youtube", "youtu.be": "youtube", "x.com": "x", "twitter.com": "x",
	"pinterest.com": "pinterest", "wa.me": "whatsapp", "whatsapp.com": "whatsapp", "threads.net": "threads",
}

var (
	sirenRe       = regexp.MustCompile(`(?i)(siren|siret|rcs)[^0-9]{0,40}(\d{3}\s?\d{3}\s?\d{3})`)
	registryURLRe = regexp.MustCompile(`(?:societe\.com|pappers\.fr|annuaire-entreprises\.data\.gouv\.fr|infogreffe\.fr|verif\.com)/[^\s?#]*?(\d{9})(?:\D|$)`)
)

// businessPerKind bounds the pages read for one kind, so a site with a page per
// neighbourhood still gets its about, prices and legal pages read.
var businessPerKind = map[string]int{"offer": 3, "proof": 2}

// nameQueries tries the name a site shows, then its shorter forms, since a
// trade name rarely matches the legal one word for word.
func nameQueries(name, city string) []string {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		for _, o := range out {
			if o == s {
				return
			}
		}
		if s != "" {
			out = append(out, s)
		}
	}
	if city != "" {
		add(name + " " + city)
	}
	add(name)
	for _, sep := range []string{" - ", " – ", " | ", ","} {
		if i := strings.Index(name, sep); i > 0 {
			head := name[:i]
			if city != "" {
				add(head + " " + city)
			}
			add(head)
		}
	}
	if len(out) > 4 {
		out = out[:4]
	}
	return out
}

// readBusiness reads what a business publishes about itself and what others
// say about it, all at once: the pages of its site that matter, its social
// pages, what searches find about its reviews, and the official register.
func (m *Module) readBusiness(ctx context.Context, raw json.RawMessage) (tool.Result, error) {
	var p businessParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return errResult(err), err
	}
	p.URL, p.Name, p.City = strings.TrimSpace(p.URL), strings.TrimSpace(p.Name), strings.TrimSpace(p.City)
	if p.URL == "" && p.Name == "" {
		err := fmt.Errorf("url or name is required")
		return errResult(err), err
	}
	started := time.Now()
	ctx, cancel := context.WithTimeout(ctx, businessBudget)
	defer cancel()
	cfg, client, backend, _ := m.snapshot()

	out := map[string]any{}
	var notes []string
	var home businessPage
	var links []pageview.Node
	var homeText string
	if p.URL != "" {
		target, err := normalizeURL(p.URL)
		if err != nil {
			return errResult(err), err
		}
		if err := m.checkDomain(target.Hostname()); err != nil {
			return errResult(err), err
		}
		doc, err := m.loadDoc(ctx, client, target.String(), cfg)
		if err != nil {
			notes = append(notes, "the website did not answer: "+err.Error())
		} else if root := parseHTML(doc.body); root != nil {
			home = businessPage{Kind: "home", URL: doc.finalURL, Title: extractTitle(root)}
			homeText = render(mainContent(root), true)
			home.Content = truncateRunes(homeText, businessHomeChars)
			if d := extractMetaDescription(root); d != "" {
				out["description"] = d
			}
			if p.Name == "" {
				p.Name = siteName(root, home.Title)
			}
			links = pageview.FromHTML(root, doc.finalURL).Nodes
		}
	}
	if p.Name != "" {
		out["name"] = p.Name
	}

	base := home.URL
	picked := pickBusinessPages(base, links)
	socials, mapsURL, emails, phones := businessContacts(base, links)

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		pages    = make([]businessPage, len(picked))
		reviews  []searchResult
		mentions []searchResult
	)
	sem := make(chan struct{}, businessWorkers)
	run := func(f func()) {
		wg.Add(1)
		go func() {
			defer safego.Recover("web.readBusiness")
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			f()
		}()
	}
	for i, pg := range picked {
		i, pg := i, pg
		run(func() {
			pages[i] = pg
			if err := m.checkDomain(hostOf(pg.URL)); err != nil {
				pages[i].Error = err.Error()
				return
			}
			doc, err := m.loadDoc(ctx, client, pg.URL, cfg)
			if err != nil {
				pages[i].Error = err.Error()
				return
			}
			if root := parseHTML(doc.body); root != nil {
				pages[i].URL = doc.finalURL
				pages[i].Title = extractTitle(root)
				pages[i].Content = truncateRunes(render(mainContent(root), true), businessPageChars)
			}
		})
	}
	for i := range socials {
		i := i
		run(func() {
			title, desc := m.socialPreview(ctx, client, socials[i].URL)
			mu.Lock()
			socials[i].Title, socials[i].Description = title, truncateRunes(desc, businessSocialChars)
			mu.Unlock()
		})
	}
	if p.Name != "" {
		where := strings.TrimSpace(p.Name + " " + p.City)
		if home.URL != "" {
			where = strings.TrimSpace(where + " " + strings.TrimPrefix(hostOf(home.URL), "www."))
		}
		run(func() {
			r := m.businessSearch(ctx, backend, cfg, where+" avis clients")
			mu.Lock()
			reviews = r
			mu.Unlock()
		})
		run(func() {
			r := m.businessSearch(ctx, backend, cfg, where)
			mu.Lock()
			mentions = r
			mu.Unlock()
		})
	}
	wg.Wait()

	all := homeText
	for _, pg := range pages {
		all += "\n" + pg.Content
	}
	country := strings.ToLower(strings.TrimSpace(p.Country))
	if country == "" || country == "fr" || country == "france" {
		siren, from := "", ""
		if mm := sirenRe.FindStringSubmatch(all); mm != nil {
			siren, from = strings.ReplaceAll(mm[2], " ", ""), "found on the website"
		}
		if siren == "" {
			for _, r := range append(append([]searchResult{}, mentions...), reviews...) {
				if mm := registryURLRe.FindStringSubmatch(r.URL); mm != nil {
					siren, from = mm[1], "found in a register listing ("+hostOf(r.URL)+"): check the name"
					break
				}
			}
		}
		queries := []string{siren}
		if siren == "" {
			from = "by name: check the address before using it"
			queries = nameQueries(p.Name, p.City)
		}
		for _, q := range queries {
			reg, err := m.registerLookup(ctx, client, q)
			if err != nil {
				notes = append(notes, "register: "+err.Error())
				break
			}
			if len(reg) > 0 {
				out["register"] = reg
				out["register_match"] = from
				break
			}
		}
	}

	if home.URL != "" {
		out["home"] = home
	}
	kept := make([]businessPage, 0, len(pages))
	for _, pg := range pages {
		if pg.Content != "" || pg.Error != "" {
			kept = append(kept, pg)
		}
	}
	out["pages"] = kept
	out["social"] = socials
	if mapsURL != "" {
		out["google_maps"] = mapsURL
	}
	if len(emails) > 0 {
		out["emails"] = emails
	}
	if len(phones) > 0 {
		out["phones"] = phones
	}
	out["reviews_search"] = reviews
	out["web_mentions"] = mentions
	if ctx.Err() != nil {
		notes = append(notes, "stopped at the time limit: what is here was read in time")
	}
	if len(notes) > 0 {
		out["notes"] = notes
	}
	out["took_seconds"] = int(time.Since(started).Seconds())
	return tool.Result{Success: true, Data: out, Display: &tool.DisplayHint{Type: "json", Title: "Business: " + firstNonEmpty(p.Name, p.URL)}}, nil
}

func siteName(root *html.Node, title string) string {
	if n := findFirst(root, func(n *html.Node) bool {
		return n.DataAtom == atom.Meta && strings.EqualFold(attr(n, "property"), "og:site_name")
	}); n != nil {
		if s := strings.TrimSpace(attr(n, "content")); s != "" {
			return s
		}
	}
	for _, sep := range []string{" | ", " - ", " – ", " — ", " · "} {
		if i := strings.Index(title, sep); i > 0 {
			return strings.TrimSpace(title[:i])
		}
	}
	return strings.TrimSpace(title)
}

func metaContent(root *html.Node, keys ...string) string {
	for _, k := range keys {
		n := findFirst(root, func(n *html.Node) bool {
			return n.DataAtom == atom.Meta && (strings.EqualFold(attr(n, "property"), k) || strings.EqualFold(attr(n, "name"), k))
		})
		if n != nil {
			if s := strings.TrimSpace(attr(n, "content")); s != "" {
				return s
			}
		}
	}
	return ""
}

// pickBusinessPages keeps, per kind, the first same-site link whose path or
// text names it, up to businessPages pages.
func pickBusinessPages(base string, links []pageview.Node) []businessPage {
	if base == "" {
		return nil
	}
	host := strings.TrimPrefix(hostOf(base), "www.")
	seen := map[string]bool{strings.TrimRight(base, "/"): true}
	byKind := map[string][]businessPage{}
	for _, n := range links {
		if n.Role != pageview.RoleLink || n.URL == "" {
			continue
		}
		u := absoluteURL(base, n.URL)
		pu, err := url.Parse(u)
		if err != nil || (pu.Scheme != "http" && pu.Scheme != "https") || strings.TrimPrefix(pu.Hostname(), "www.") != host {
			continue
		}
		pu.Fragment = ""
		key := strings.TrimRight(pu.String(), "/")
		if seen[key] {
			continue
		}
		hay := strings.ToLower(pu.Path + " " + n.Name)
		for _, k := range pageKinds {
			if containsAny(hay, k.words) {
				seen[key] = true
				byKind[k.kind] = append(byKind[k.kind], businessPage{Kind: k.kind, URL: pu.String()})
				break
			}
		}
	}
	var out []businessPage
	for round := 0; len(out) < businessPages; round++ {
		added := false
		for _, k := range pageKinds {
			limit := businessPerKind[k.kind]
			if limit == 0 {
				limit = 1
			}
			if list := byKind[k.kind]; round < len(list) && round < limit && len(out) < businessPages {
				out = append(out, list[round])
				added = true
			}
		}
		if !added {
			break
		}
	}
	return out
}

func containsAny(s string, words []string) bool {
	for _, w := range words {
		if strings.Contains(s, w) {
			return true
		}
	}
	return false
}

func businessContacts(base string, links []pageview.Node) (socials []businessSocial, maps string, emails, phones []string) {
	seen := map[string]bool{}
	for _, n := range links {
		if n.Role != pageview.RoleLink || n.URL == "" {
			continue
		}
		raw := strings.TrimSpace(n.URL)
		low := strings.ToLower(raw)
		switch {
		case strings.HasPrefix(low, "mailto:"):
			e := strings.SplitN(strings.TrimPrefix(raw[7:], "//"), "?", 2)[0]
			if e != "" && !seen[e] {
				seen[e] = true
				emails = append(emails, e)
			}
			continue
		case strings.HasPrefix(low, "tel:"):
			t := strings.TrimSpace(raw[4:])
			if t != "" && !seen[t] {
				seen[t] = true
				phones = append(phones, t)
			}
			continue
		}
		u := absoluteURL(base, raw)
		pu, err := url.Parse(u)
		if err != nil {
			continue
		}
		h := strings.TrimPrefix(strings.ToLower(pu.Hostname()), "www.")
		if maps == "" && (strings.HasPrefix(h, "maps.google.") || h == "maps.app.goo.gl" || h == "g.page" || (h == "goo.gl" && strings.HasPrefix(pu.Path, "/maps")) || (strings.HasPrefix(h, "google.") && strings.HasPrefix(pu.Path, "/maps"))) {
			maps = u
			continue
		}
		for suffix, network := range socialHosts {
			if h == suffix || strings.HasSuffix(h, "."+suffix) {
				if strings.Trim(pu.Path, "/") == "" || strings.Contains(pu.Path, "/sharer") || strings.Contains(pu.Path, "/share") || strings.Contains(pu.Path, "/intent") {
					break
				}
				if !seen[network] {
					seen[network] = true
					socials = append(socials, businessSocial{Network: network, URL: u})
				}
				break
			}
		}
	}
	sort.SliceStable(socials, func(i, j int) bool { return socials[i].Network < socials[j].Network })
	return
}

// socialPreview reads what a social page shows without signing in: its title
// and description (often the bio and the follower count).
func (m *Module) socialPreview(ctx context.Context, client *http.Client, u string) (string, string) {
	if m.checkDomain(hostOf(u)) != nil {
		return "", ""
	}
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	doc, err := m.download(cctx, client, u)
	if err != nil || doc.body == "" {
		return "", ""
	}
	root := parseHTML(doc.body)
	if root == nil {
		return "", ""
	}
	return firstNonEmpty(metaContent(root, "og:title"), extractTitle(root)), firstNonEmpty(metaContent(root, "og:description", "description"), extractMetaDescription(root))
}

func (m *Module) businessSearch(ctx context.Context, backend *http.Client, cfg Config, q string) []searchResult {
	res, err := m.runBackend(ctx, backend, cfg, cfg.SearchBackend, q, 8, searchOpts{})
	if err != nil && cfg.SearchFallback != "" && cfg.SearchFallback != cfg.SearchBackend {
		res, err = m.runBackend(ctx, backend, cfg, cfg.SearchFallback, q, 8, searchOpts{})
	}
	if err != nil {
		return nil
	}
	return dedupByURL(m.filterByDomain(res))
}

func (m *Module) registerLookup(ctx context.Context, client *http.Client, q string) ([]map[string]any, error) {
	if m.checkDomain(hostOf(registerEndpoint)) != nil {
		return nil, nil
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(cctx, http.MethodGet, registerEndpoint+"?"+url.Values{"q": {q}, "per_page": {"3"}}.Encode(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var body struct {
		Results []struct {
			NomComplet          string `json:"nom_complet"`
			Siren               string `json:"siren"`
			ActivitePrincipale  string `json:"activite_principale"`
			NatureJuridique     string `json:"nature_juridique"`
			DateCreation        string `json:"date_creation"`
			TrancheEffectif     string `json:"tranche_effectif_salarie"`
			EtatAdministratif   string `json:"etat_administratif"`
			NombreEtablissement int    `json:"nombre_etablissements_ouverts"`
			Siege               struct {
				Adresse string `json:"adresse"`
			} `json:"siege"`
			Dirigeants []struct {
				Nom          string `json:"nom"`
				Prenoms      string `json:"prenoms"`
				Denomination string `json:"denomination"`
				Qualite      string `json:"qualite"`
			} `json:"dirigeants"`
		} `json:"results"`
	}
	if err := readJSON(resp, &body); err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(body.Results))
	for _, r := range body.Results {
		var leaders []string
		for _, d := range r.Dirigeants {
			who := strings.TrimSpace(firstNonEmpty(strings.TrimSpace(d.Prenoms+" "+d.Nom), d.Denomination))
			if who != "" {
				leaders = append(leaders, strings.TrimSpace(who+" ("+d.Qualite+")"))
			}
		}
		state := "active"
		if r.EtatAdministratif == "C" {
			state = "closed"
		}
		out = append(out, map[string]any{
			"name": r.NomComplet, "siren": r.Siren, "activity_code": r.ActivitePrincipale, "legal_form_code": r.NatureJuridique,
			"created": r.DateCreation, "headcount_code": r.TrancheEffectif, "state": state, "open_sites": r.NombreEtablissement,
			"address": r.Siege.Adresse, "managers": leaders,
		})
	}
	return out, nil
}
