package main

import (
	"log"

	"github.com/zapprobr/zapgate/internal/config"
	"github.com/zapprobr/zapgate/internal/server"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatal(err)
	}
	srv := server.New(server.Deps{APIKey: cfg.APIKey, Port: cfg.Port})
	log.Printf("zapgate listening on :%s", cfg.Port)
	log.Fatal(srv.ListenAndServe())
}
