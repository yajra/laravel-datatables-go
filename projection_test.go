package datatables

import (
	"testing"

	"go.laravel.com/db"
)

func TestProjectionSources(t *testing.T) {
	cfg := Config{Blacklist: []string{"users.password"}}
	for _, tc := range []struct {
		dialect    db.Dialect
		selectList string
		source     string
		allowed    bool
	}{
		{db.SQLite, `"users"."password" AS label, users.name AS LABEL`, "label", false},
		{db.SQLite, `users.name AS label, ((users.password)) AS Label`, "label", false},
		{db.SQLite, `users.name AS label, posts.password AS other`, "users.name", true},
		{db.SQLite, `posts.password AS label`, "posts.password", true},
		{db.SQLite, `users.password ->> 'a,b' AS label`, "label", false},
		{db.SQLite, `coalesce(users.name, '(from,x)') AS title, users.password/**/AS/**/label`, "label", false},
		{db.SQLite, `COUNT(users.password) AS label, users.*`, "label", true},
		{db.SQLite, `posts.*`, "posts.label", true},
		{db.SQLite, `users.*, posts.label`, "posts.label", true},
		{db.SQLite, `users.*, posts.*`, "label", true},
		{db.Postgres, `DISTINCT ON (coalesce(users.name, 'a,b'), users.id) users.password AS label`, "label", false},
		{db.Postgres, `$tag$-- ( /* $tag$ AS title, users.password AS label`, "label", false},
		{db.Postgres, `users.password /* a /* nested */ ( */ AS label`, "label", false},
		{db.MySQL, "DISTINCTROW HIGH_PRIORITY SQL_BUFFER_RESULT `users`.`password` AS label", "label", false},
		{db.MariaDB, "users.id--1 AS number, # description (\nusers.password label", "label", false},
	} {
		p := parseProjection("select "+tc.selectList+" from users", tc.dialect)
		name, allowed := p.resolve("label", cfg)
		if allowed != tc.allowed || name != tc.source {
			t.Errorf("%s: got %s, allowed=%t", tc.selectList, name, allowed)
		}
	}
}

func TestBlacklistNormalizesRequestPaths(t *testing.T) {
	cfg := Config{Blacklist: []string{"users.password", "remember_token"}}
	for _, column := range []string{"password", "USERS.PASSWORD", "main.users.password", "users[, ].password", "users.password->hash", "users.password AS hash", "u.remember_token"} {
		if !cfg.denied(column) {
			t.Errorf("expected %q to be excluded", column)
		}
	}
	if !cfg.allows("posts.password", "password", true) || cfg.denied("notpassword") {
		t.Fatal("distinct columns must remain usable")
	}
}
