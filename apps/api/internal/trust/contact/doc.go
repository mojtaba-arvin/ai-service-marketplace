// Package contact defines the fail-closed domain contract for privacy-preserving
// order contact relay. It keeps participant contact addresses inside the trusted
// resolver/provider boundary and exposes only masked relay addresses to clients.
// A concrete policy, persistent store, and production provider must be supplied
// by application composition; this package does not invent defaults.
package contact
