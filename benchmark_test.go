package datatables_test

import (
	"fmt"
	"testing"

	dt "github.com/yajra/laravel-datatables-go"
	laravel "go.laravel.com"
	"go.laravel.com/config"
)

type benchmarkUser struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
}

func BenchmarkCollection(b *testing.B) {
	app, err := laravel.New(laravel.Options{Env: config.NewEnv(map[string]string{"APP_ENV": "testing"}), Packages: []laravel.Package{dt.New()}})
	if err != nil {
		b.Fatal(err)
	}
	defer app.Close()
	ctx := app.Context(b.Context())
	rows := make([]benchmarkUser, 100000)
	for i := range rows {
		rows[i] = benchmarkUser{int64(i + 1), fmt.Sprintf("User %05d", i+1)}
	}
	in := dt.Input{Draw: 1, Start: 0, Length: 25, Columns: []dt.InputColumn{{Data: "id"}, {Data: "name"}}}
	for _, mode := range []string{"page", "sort-id", "sort-name", "filter"} {
		b.Run(mode, func(b *testing.B) {
			input := in
			switch mode {
			case "sort-id":
				input.Order = []dt.Order{{Column: 0, Dir: "asc"}}
			case "sort-name":
				input.Order = []dt.Order{{Column: 1, Dir: "desc"}}
			case "filter":
				input.Search.Value = "User 09999"
			}
			b.ReportAllocs()
			for b.Loop() {
				got, err := dt.For(ctx, input).Collection(rows).EscapeColumns().ToArray()
				if err != nil || got["recordsTotal"] != 100000 {
					b.Fatalf("bad draw: %v", err)
				}
			}
		})
	}
}
