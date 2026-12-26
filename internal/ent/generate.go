// Package ent holds the database schema (in ./schema) and the code ent
// generates from it. Never edit the generated files by hand: change the schema
// and run `go generate ./...`.
package ent

//go:generate go tool ent generate --feature sql/versioned-migration ./schema
