package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"example.com/datatables-demo/bootstrap"
	"example.com/datatables-demo/handlers"
	laravel "go.laravel.com"
	"go.laravel.com/db"
)

// Exercise the installed consumer with real web middleware, cookies and views.
func TestDemo(t *testing.T) {
	app, err := laravel.New(bootstrap.Options("http://localhost", "sqlite::memory:"))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	ctx := app.Context(t.Context())
	if err := bootstrap.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(app)
	defer server.Close()
	client := server.Client()
	client.Jar, err = cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}

	request := func(path, form, token string, status int) (http.Header, []byte) {
		t.Helper()
		method := http.MethodGet
		if form != "" {
			method = http.MethodPost
		}
		req, err := http.NewRequestWithContext(t.Context(), method, server.URL+path, strings.NewReader(form))
		if err != nil {
			t.Fatal(err)
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set("Accept", "application/json")
			if token != "" {
				req.Header.Set("X-CSRF-TOKEN", token)
			}
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != status {
			t.Fatalf("%s %s returned %d, want %d: %.200s", method, path, res.StatusCode, status, body)
		}
		return res.Header, body
	}

	_, home := request("/", "", "", 200)
	match := regexp.MustCompile(`<meta name="csrf-token" content="([^"]+)">`).FindSubmatch(home)
	if match == nil {
		t.Fatal("missing CSRF token")
	}
	token := string(match[1])
	for path, expected := range map[string]string{
		"/?source=query": "/users/query", "/?source=collection": "/users/collection",
		"/users/options": `"type":"POST"`, "/buttons": "users.csv",
		"/editor": "Editor users", "/editor?trash=1": "Trash users",
		"/vendor/datatables/datatables.js": "export function mountDataTable",
		"/demo.js":                         "X-CSRF-TOKEN", "/demo.css": ".panel",
	} {
		_, body := request(path, "", "", 200)
		if !bytes.Contains(body, []byte(expected)) {
			t.Errorf("%s missing %q: %.150s", path, expected, body)
		}
	}
	const draw = "draw=7&start=0&length=10&columns[0][data]=id&columns[1][data]=name&search[value]=Grace+Hopper"
	request("/users/data", draw, "", 403)
	for _, path := range []string{"/users/data", "/users/query", "/users/collection", "/buttons"} {
		_, body := request(path, draw, token, 200)
		var result struct {
			Draw, RecordsTotal, RecordsFiltered int
			Data                                []handlers.User
		}
		if err := json.Unmarshal(body, &result); err != nil || result.Draw != 7 || result.RecordsTotal != 100000 || result.RecordsFiltered != 1 || len(result.Data) != 1 || result.Data[0] != (handlers.User{ID: 3, Name: "Grace Hopper"}) {
			t.Fatalf("%s draw: %.200s (%v)", path, body, err)
		}
	}
	headers, csv := request("/buttons", draw+"&action=csv", token, 200)
	if !strings.Contains(headers.Get("Content-Disposition"), "users.csv") || string(csv) != "\uFEFF\"ID\",\"Name\"\r\n\"3\",\"Grace Hopper\"\r\n" {
		t.Errorf("unexpected export: %.150q", csv)
	}

	const create = "action=create&data[0][name]=Mina&data[0][team]=Design"
	request("/editor", create, "", 403)
	_, invalid := request("/editor", create+"&data[0][attachment]=missing", token, 200)
	if !bytes.Contains(invalid, []byte("Choose an uploaded attachment")) {
		t.Fatalf("attachment validation: %s", invalid)
	}
	_, created := request("/editor", create, token, 200)
	if !bytes.Contains(created, []byte(`"name":"Mina"`)) {
		t.Fatalf("create: %s", created)
	}
	_, count := request("/editor", "action=countUsers", token, 200)
	if strings.TrimSpace(string(count)) != "4" {
		t.Fatalf("expected four users: %s", count)
	}
	request("/editor", "action=remove&data[4][id]=4", token, 200)
	_, trash := request("/editor/data?trash=1", "draw=1&start=0&length=10", token, 200)
	if !bytes.Contains(trash, []byte(`"name":"Mina"`)) || bytes.Contains(trash, []byte("Grace")) {
		t.Errorf("trash: %s", trash)
	}

	// Restarting should preserve a deliberately emptied Editor dataset.
	if _, err := db.Unprepared(ctx, "delete from editor_users"); err != nil {
		t.Fatal(err)
	}
	if err := bootstrap.Seed(ctx); err != nil {
		t.Fatal(err)
	}
	_, count = request("/editor", "action=countUsers", token, 200)
	if strings.TrimSpace(string(count)) != "0" {
		t.Errorf("restored deleted seed data: %s", count)
	}
}
