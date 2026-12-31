package storage

import "time"

// A background loop runs its queries on one goroutine. When the Postgres node loses power no FIN or RST
// arrives, so a query with no deadline blocks and the loop never runs again.
const (
	// QueryTimeout bounds one short query of a background loop, such as a claim or a list.
	QueryTimeout = 10 * time.Second
	// rollbackTimeout bounds a rollback, which runs after the caller's context may have ended.
	rollbackTimeout = 5 * time.Second
	// sessionLockTimeout bounds one try and one ping of a session lock.
	sessionLockTimeout = 5 * time.Second
	// poolPingTimeout bounds the ping of a connection that sat idle. Without it a dead connection uses up its
	// caller's whole deadline.
	poolPingTimeout = 2 * time.Second
)
