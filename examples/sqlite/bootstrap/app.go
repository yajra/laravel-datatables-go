package bootstrap

import (
	"context"
	"os"

	"example.com/datatables-demo/database"
	"example.com/datatables-demo/handlers"
	"github.com/yajra/laravel-datatables-go"
	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/crypt"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/routing"
)

func Options(url, databaseURL string) laravel.Options {
	return laravel.Options{
		Env: config.NewEnv(map[string]string{
			"APP_ENV": "local", "APP_DEBUG": "false", "APP_URL": url, "APP_KEY": crypt.GenerateKey(crypt.AES256CBC),
			"SESSION_DRIVER": "memory", "DATABASE_URL": databaseURL,
		}),
		Packages: []laravel.Package{datatables.New()},
		Drivers:  []db.Driver{sqlite.Driver},
		Views:    os.DirFS("resources/views"),
		Routes:   laravel.Routes{Web: routes},
	}
}

func routes(router *routing.Router, cfg *config.Config) {
	router.Get("/", handlers.Index)
	router.Prefix("users").Name("users.").Group(func(r *routing.Router) {
		r.Singleton("options", routing.Singleton{Show: handlers.ShowOptions})
		for _, source := range []string{"data", "query", "collection"} {
			draw := handlers.Users(source)
			r.Resource(source, routing.Resource{Index: draw, Store: draw})
		}
	})
	router.Resource("buttons", routing.Resource{Index: handlers.ButtonsIndex, Store: handlers.ButtonsStore})
	if cfg.App.Env == config.Local || cfg.App.Env == config.Testing {
		router.Resource("editor", routing.Resource{Index: handlers.EditorIndex, Store: handlers.EditorStore})
		router.Post("/editor/data", handlers.EditorDataStore)
	}
}

// Seed creates each dataset once, including the case where a user later
// permanently removes every Editor row.
func Seed(ctx context.Context) error {
	return db.Transaction(ctx, func(tx context.Context) error {
		for _, name := range []string{"users", "editor_users"} {
			count, err := db.Table("sqlite_master").WhereEq("type", "table").WhereEq("name", name).Count(tx)
			if err != nil {
				return err
			}
			if count == 0 {
				sql, err := database.Seeds.ReadFile(name + ".sql")
				if err != nil {
					return err
				}
				if _, err = db.Unprepared(tx, string(sql)); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
