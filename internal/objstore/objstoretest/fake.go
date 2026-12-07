// Package objstoretest is an in-memory S3 server for tests: it answers the path-style calls R2 receives, refuses
// unsigned ones, and serves signed reads with the type they ask for.
package objstoretest

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
)

type Fake struct {
	mu      sync.Mutex
	objects map[string][]byte
	types   map[string]string
	caches  map[string]string
	Signed  int
	Server  *httptest.Server
}

func New() *Fake {
	f := &Fake{objects: map[string][]byte{}, types: map[string]string{}, caches: map[string]string{}}
	f.Server = httptest.NewServer(f)
	return f
}

func (f *Fake) Close() { f.Server.Close() }

// Object is what the bucket holds at bucket/key.
func (f *Fake) Object(bucket, key string) ([]byte, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, ok := f.objects[bucket+"/"+key]
	return b, ok
}

// Count is how many objects all buckets hold.
func (f *Fake) Count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.objects)
}

// list answers ListObjectsV2 in one page.
func (f *Fake) list(w http.ResponseWriter, bucket, prefix string) {
	var keys []string
	for k := range f.objects {
		if strings.HasPrefix(k, bucket+"/"+prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><Name>` + bucket + `</Name><IsTruncated>false</IsTruncated><KeyCount>` + strconv.Itoa(len(keys)) + `</KeyCount>`)
	for _, k := range keys {
		b.WriteString("<Contents><Key>" + html.EscapeString(strings.TrimPrefix(k, bucket+"/")) + "</Key><Size>" + strconv.Itoa(len(f.objects[k])) + "</Size></Contents>")
	}
	b.WriteString("</ListBucketResult>")
	w.Header().Set("Content-Type", "application/xml")
	_, _ = io.WriteString(w, b.String())
}

func (f *Fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256") && r.URL.Query().Get("X-Amz-Signature") == "" {
		http.Error(w, "unsigned", http.StatusForbidden)
		return
	}
	f.Signed++
	key := strings.TrimPrefix(r.URL.Path, "/")
	if r.Method == http.MethodGet && r.URL.Query().Get("list-type") == "2" {
		f.list(w, strings.TrimSuffix(key, "/"), r.URL.Query().Get("prefix"))
		return
	}
	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		f.objects[key], f.types[key] = body, r.Header.Get("Content-Type")
		f.caches[key] = r.Header.Get("Cache-Control")
	case http.MethodGet, http.MethodHead:
		b, ok := f.objects[key]
		if !ok {
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusNotFound)
			if r.Method == http.MethodGet {
				_, _ = io.WriteString(w, `<?xml version="1.0"?><Error><Code>NoSuchKey</Code><Message>missing</Message></Error>`)
			}
			return
		}
		ct := f.types[key]
		if v := r.URL.Query().Get("response-content-type"); v != "" {
			ct = v
		}
		if v := r.URL.Query().Get("response-content-disposition"); v != "" {
			w.Header().Set("Content-Disposition", v)
		}
		w.Header().Set("Content-Type", ct)
		if cc := f.caches[key]; cc != "" {
			w.Header().Set("Cache-Control", cc)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(b)))
		if r.Method == http.MethodGet {
			_, _ = w.Write(b)
		}
	case http.MethodDelete:
		delete(f.objects, key)
		delete(f.types, key)
		w.WriteHeader(http.StatusNoContent)
	}
}
