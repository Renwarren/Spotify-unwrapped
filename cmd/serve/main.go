// Command serve runs the Wrapped service on top of ScyllaDB.
package main

import (
	"flag"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gocql/gocql"

	"unwrapped/internal/serve"
	"unwrapped/internal/store"
)

func main() {
	addr := flag.String("addr", ":8080", "address to listen on")
	host := flag.String("scylla", "127.0.0.1", "ScyllaDB host")
	conns := flag.Int("conns", 8, "connections to ScyllaDB per host, set before the load arrives")
	refresh := flag.Duration("refresh", time.Second, "how often the shown counter is refreshed")
	flag.Parse()

	db, err := store.NewScylla(store.Options{Hosts: strings.Split(*host, ","), Consistency: gocql.One, Conns: *conns, Timeout: 2 * time.Second})
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	s := serve.New(db)
	stop := s.Shown.RefreshEvery(*refresh)
	defer stop()

	log.Printf("serving on %s", *addr)
	log.Fatal((&http.Server{Addr: *addr, Handler: s.Handler()}).ListenAndServe())
}
