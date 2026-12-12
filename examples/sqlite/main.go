package main

import (
	"context"
	"flag"
	"fmt"
	"log"

	"example.com/datatables-demo/bootstrap"
	laravel "go.laravel.com"
)

func main() {
	port := flag.Int("port", 18351, "local HTTP port")
	flag.Parse()
	if err := serve(fmt.Sprintf("127.0.0.1:%d", *port)); err != nil {
		log.Fatal(err)
	}
}

func serve(addr string) error {
	app, err := laravel.New(bootstrap.Options("http://"+addr, "sqlite:database/users.sqlite"))
	if err != nil {
		return err
	}
	defer app.Close()
	ctx := app.Context(context.Background())
	if err := bootstrap.Seed(ctx); err != nil {
		return err
	}
	return app.Serve(ctx, addr)
}
