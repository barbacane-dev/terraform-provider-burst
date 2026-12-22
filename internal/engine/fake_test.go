package engine

import (
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// fakeAPI is an in-memory REST store shaped like Burst's API: POST to a
// collection creates, and GET, PATCH and DELETE act on an object path.
type fakeAPI struct {
	mu       sync.Mutex
	objects  map[string]map[string]any // object path to object
	seq      int
	requests []request
	pageSize int
	// keyFields names the body field that identifies an object created in
	// a collection, by the collection's last segment; otherwise an id is
	// assigned.
	keyFields map[string]string
	// onCreate fills server-set fields of a new object, by collection's last
	// segment; createOnly fields are returned by the create response only.
	onCreate   map[string]func(obj map[string]any)
	createOnly map[string]func(obj map[string]any) map[string]any
	clock      time.Time
}

type request struct {
	Method string
	Path   string
	Body   map[string]any
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{
		objects:    map[string]map[string]any{},
		keyFields:  map[string]string{},
		onCreate:   map[string]func(map[string]any){},
		createOnly: map[string]func(map[string]any) map[string]any{},
		pageSize:   100,
		clock:      time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	}
}

func (f *fakeAPI) now() string {
	f.clock = f.clock.Add(time.Second)
	return f.clock.Format(time.RFC3339)
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var body map[string]any
	if r.Body != nil {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	f.requests = append(f.requests, request{Method: r.Method, Path: r.URL.Path, Body: body})
	p := r.URL.Path
	segment := p[strings.LastIndex(p, "/")+1:]

	switch r.Method {
	case http.MethodPost:
		obj := map[string]any{}
		for k, v := range body {
			obj[k] = normalize(v)
		}
		key := f.keyFields[segment]
		var id string
		if key != "" {
			id, _ = obj[key].(string)
		} else {
			f.seq++
			id = fmt.Sprintf("%s_%d", strings.TrimSuffix(segment, "s"), f.seq)
			obj["id"] = id
		}
		if _, exists := f.objects[p+"/"+id]; exists {
			problem(w, http.StatusConflict, "exists")
			return
		}
		obj["updatedAt"] = f.now()
		if fill := f.onCreate[segment]; fill != nil {
			fill(obj)
		}
		f.objects[p+"/"+id] = obj
		out := copyMap(obj)
		if extra := f.createOnly[segment]; extra != nil {
			for k, v := range extra(obj) {
				out[k] = v
			}
		}
		reply(w, http.StatusCreated, out)
	case http.MethodGet:
		if obj, ok := f.objects[p]; ok {
			reply(w, http.StatusOK, obj)
			return
		}
		if segment == "widgets" || segment == "parts" {
			f.list(w, r, p)
			return
		}
		problem(w, http.StatusNotFound, "not found")
	case http.MethodPatch:
		obj, ok := f.objects[p]
		if !ok {
			problem(w, http.StatusNotFound, "not found")
			return
		}
		for k, v := range body {
			obj[k] = normalize(v)
		}
		obj["updatedAt"] = f.now()
		reply(w, http.StatusOK, obj)
	case http.MethodDelete:
		if _, ok := f.objects[p]; !ok {
			problem(w, http.StatusNotFound, "not found")
			return
		}
		delete(f.objects, p)
		w.WriteHeader(http.StatusNoContent)
	}
}

// list serves the direct children of a collection, a page at a time.
func (f *fakeAPI) list(w http.ResponseWriter, r *http.Request, p string) {
	var keys []string
	for k := range f.objects {
		if strings.HasPrefix(k, p+"/") && !strings.Contains(k[len(p)+1:], "/") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
	end := min(start+f.pageSize, len(keys))
	items := []any{}
	for _, k := range keys[start:end] {
		items = append(items, f.objects[k])
	}
	out := map[string]any{"items": items}
	if end < len(keys) {
		out["cursor"] = strconv.Itoa(end)
	}
	reply(w, http.StatusOK, out)
}

func (f *fakeAPI) set(path, field string, v any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[path][field] = v
}

func (f *fakeAPI) remove(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, path)
}

// writes returns the requests other than GET since the n-th request.
func (f *fakeAPI) writes(since int) []request {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []request
	for _, r := range f.requests[since:] {
		if r.Method != http.MethodGet {
			out = append(out, r)
		}
	}
	return out
}

func (f *fakeAPI) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

// normalize returns times in UTC with a Z, as Burst does.
func normalize(v any) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.UTC().Format(time.RFC3339)
	}
	return v
}

func copyMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"title": http.StatusText(status), "status": status, "detail": detail})
}
