module go.escarcelle.dev/jellyapi

go 1.27.5

require (
	github.com/cplieger/go/apptest v1.0.0-dev.37
	github.com/cplieger/go/core v1.0.0-dev.28
	github.com/cplieger/go/httpclient/v2 v2.0.0-dev.59
)

require (
	github.com/cplieger/go/proxyrule v1.0.0-dev.6 // indirect
	golang.org/x/net v0.65.0 // indirect
	golang.org/x/text v0.45.0 // indirect
)

// Published as github.com/cplieger/jellyapi. The module is go.escarcelle.dev/jellyapi now, from v1.0.0-dev.60 on.
retract [v1.0.0-dev.1, v1.0.0-dev.59]
