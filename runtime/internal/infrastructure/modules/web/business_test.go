package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReadBusiness_ReadsThePagesThatMatterAndFindsItsNetworksAndReviews(t *testing.T) {
	var srv *httptest.Server
	page := func(title, body string) string {
		return "<html><head><title>" + title + "</title></head><body><main><h1>" + title + "</h1><p>" + body + "</p></main></body></html>"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		fmt.Fprint(w, `<html><head><title>Salon Lila | Coiffure à Lyon</title><meta name="description" content="Coiffure bio à Lyon"></head><body>
<nav><a href="/a-propos">Qui sommes-nous</a><a href="/tarifs">Nos tarifs</a><a href="/blog/coupe-ete">Blog</a><a href="/mentions-legales">Mentions légales</a></nav>
<main><h1>Salon Lila</h1><p>Coiffure bio depuis 2012.</p></main>
<footer><a href="https://www.facebook.com/salonlila">Facebook</a><a href="https://www.facebook.com/sharer.php?u=x">Partager</a><a href="https://maps.app.goo.gl/abc">Plan</a><a href="mailto:bonjour@lila.example">Écrire</a><a href="tel:+33478000000">Appeler</a></footer></body></html>`)
	})
	mux.HandleFunc("/a-propos", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, page("Notre histoire", "Lila a ouvert le salon en 2012 après dix ans chez un grand coiffeur."))
	})
	mux.HandleFunc("/tarifs", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, page("Tarifs", "Coupe femme 45 €, coloration végétale 70 €."))
	})
	mux.HandleFunc("/mentions-legales", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, page("Mentions légales", "SARL Lila, RCS Lyon 812 345 678."))
	})
	mux.HandleFunc("/search", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		json.NewEncoder(w).Encode(map[string]any{"results": []map[string]string{{"title": "Avis " + q, "url": srv.URL + "/avis?q=" + q, "content": "4,8/5 sur 120 avis"}}})
	})
	srv = httptest.NewServer(mux)
	defer srv.Close()

	m := newTestModule(Config{SearchBackend: "searxng", APIKeys: map[string]string{"searxng_url": srv.URL}, BlockedDomains: []string{"facebook.com", "recherche-entreprises.api.gouv.fr"}})
	raw, _ := json.Marshal(map[string]any{"url": srv.URL, "city": "Lyon"})
	res, err := m.readBusiness(context.Background(), raw)
	if err != nil || !res.Success {
		t.Fatalf("read_business: %v %+v", err, res)
	}
	data, _ := json.Marshal(res.Data)
	s := string(data)
	for _, want := range []string{"Salon Lila", "dix ans chez un grand coiffeur", "Coupe femme 45", "812 345 678", `"network":"facebook"`, "maps.app.goo.gl", "bonjour@lila.example", "+33478000000", "4,8/5 sur 120 avis", "Coiffure bio à Lyon"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in %s", want, s)
		}
	}
	if strings.Contains(s, "coupe-ete") || strings.Contains(s, "sharer") {
		t.Errorf("a blog post or a share button is not a page about the business: %s", s)
	}
	if !strings.Contains(s, `"name":"Salon Lila"`) {
		t.Errorf("the name comes from the site's title: %s", s)
	}
}
