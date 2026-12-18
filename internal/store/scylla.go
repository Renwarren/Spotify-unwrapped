package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gocql/gocql"
)

// Scylla keeps reports in ScyllaDB (or Cassandra). A user is a partition, so a
// whole report is one partition read; the version and story are clustering
// columns. In Bigtable terms: the user is the row key and "version:story" is the
// column qualifier.
//
//	stories: PRIMARY KEY ((user_id), version, story)
//	markers: PRIMARY KEY (user_id)
type Scylla struct{ session *gocql.Session }

// Options configure the connection.
type Options struct {
	Hosts       []string
	Consistency gocql.Consistency // One on a single node
	Conns       int               // connections per host
	Timeout     time.Duration
}

// NewScylla creates the keyspace and tables if they are missing, and connects.
func NewScylla(o Options) (*Scylla, error) {
	if o.Timeout == 0 {
		o.Timeout = 5 * time.Second
	}
	if o.Conns == 0 {
		o.Conns = 2
	}

	admin := gocql.NewCluster(o.Hosts...)
	admin.Timeout, admin.ConnectTimeout = 30*time.Second, 30*time.Second
	session, err := admin.CreateSession()
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	for _, stmt := range []string{
		`CREATE KEYSPACE IF NOT EXISTS wrapped WITH replication = {'class': 'NetworkTopologyStrategy', 'replication_factor': 1}`,
		`CREATE TABLE IF NOT EXISTS wrapped.stories (user_id bigint, version int, story text, body blob, PRIMARY KEY ((user_id), version, story))`,
		`CREATE TABLE IF NOT EXISTS wrapped.markers (user_id bigint PRIMARY KEY, version int, stories int)`,
	} {
		if err := session.Query(stmt).Exec(); err != nil {
			session.Close()
			return nil, fmt.Errorf("create schema: %w", err)
		}
	}
	session.Close()

	c := gocql.NewCluster(o.Hosts...)
	c.Keyspace = "wrapped"
	c.Consistency = o.Consistency
	c.NumConns = o.Conns
	c.Timeout = o.Timeout
	s, err := c.CreateSession()
	if err != nil {
		return nil, fmt.Errorf("connect to keyspace: %w", err)
	}
	return &Scylla{session: s}, nil
}

func (s *Scylla) Close() { s.session.Close() }

// PutStories writes a version's stories as one batch. They share a partition, so
// the batch is a single atomic write.
func (s *Scylla) PutStories(ctx context.Context, user uint32, version int, stories map[Story][]byte) error {
	b := s.session.NewBatch(gocql.UnloggedBatch).WithContext(ctx)
	for name, body := range stories {
		b.Query(`INSERT INTO stories (user_id, version, story, body) VALUES (?, ?, ?, ?)`, int64(user), version, string(name), body)
	}
	return s.session.ExecuteBatch(b)
}

func (s *Scylla) Publish(ctx context.Context, user uint32, version, stories int) error {
	return s.session.Query(`INSERT INTO markers (user_id, version, stories) VALUES (?, ?, ?)`, int64(user), version, stories).WithContext(ctx).Exec()
}

func (s *Scylla) Get(ctx context.Context, user uint32) (Report, error) {
	var version, count int
	err := s.session.Query(`SELECT version, stories FROM markers WHERE user_id = ?`, int64(user)).WithContext(ctx).Scan(&version, &count)
	if errors.Is(err, gocql.ErrNotFound) {
		return Report{}, ErrNotPublished
	}
	if err != nil {
		return Report{}, err
	}

	report := Report{Version: version, Stories: make(map[Story][]byte, count)}
	iter := s.session.Query(`SELECT story, body FROM stories WHERE user_id = ? AND version = ?`, int64(user), version).WithContext(ctx).Iter()
	var name string
	var body []byte
	for iter.Scan(&name, &body) {
		report.Stories[Story(name)] = append([]byte(nil), body...)
	}
	if err := iter.Close(); err != nil {
		return Report{}, err
	}
	if len(report.Stories) != count {
		return Report{}, ErrIncomplete
	}
	return report, nil
}
