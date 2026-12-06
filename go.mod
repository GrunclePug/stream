module github.com/grunclepug/stream

go 1.27.4

tool (
	hazelnut.eclair.cafe/wlcl/cmd/wlclgen
	honnef.co/go/tools/cmd/staticcheck
)

require (
	github.com/grunclepug/rig v0.1.0
	hazelnut.eclair.cafe/wlcl v1.1.2
)

require (
	github.com/BurntSushi/toml v1.4.1-0.20240526193622-a339e1f7089c // indirect
	golang.org/x/exp/typeparams v0.0.0-20231108232855-2478ac86f678 // indirect
	golang.org/x/mod v0.41.0 // indirect
	golang.org/x/sync v0.23.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/tools v0.51.0 // indirect
	honnef.co/go/tools v0.8.2 // indirect
)

replace hazelnut.eclair.cafe/wlcl => github.com/grunclepug/wlcl v1.1.3-0.20261206022649-a5f9893fb915
