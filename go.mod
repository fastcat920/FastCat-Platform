module fastcat.local/platform

go 1.26.0

require (
	github.com/jackc/pgx/v5 v5.9.2
	github.com/quic-go/quic-go v0.66.0
	github.com/shadowsocks/go-shadowsocks2 v0.1.5
	github.com/yuin/goldmark v1.7.13
	golang.org/x/crypto v0.57.0
	golang.org/x/image v0.46.0
	golang.org/x/net v0.59.0
	golang.org/x/sys v0.48.0
	google.golang.org/protobuf v1.36.10
	gvisor.dev/gvisor v0.0.0-20260122175437-89a5d21be8f0
)

require filippo.io/age v1.2.1

require (
	github.com/Microsoft/go-winio v0.6.2
	github.com/riobard/go-bloom v0.0.0-20200614022211-cdc8013cb5b3 // indirect
	github.com/vishvananda/netns v0.0.5 // indirect
)

require (
	github.com/ebitengine/purego v0.9.0
	github.com/google/btree v1.1.2 // indirect
	github.com/jackc/pgpassfile v1.0.0 // indirect
	github.com/jackc/pgservicefile v0.0.0-20240606120523-5a60cdf6a761 // indirect
	github.com/jackc/puddle/v2 v2.2.2 // indirect
	github.com/oschwald/maxminddb-golang v1.12.0
	github.com/skip2/go-qrcode v0.0.0-20200617195104-da1b6568686e
	github.com/vishvananda/netlink v1.3.1
	golang.org/x/exp v0.0.0-20231110203233-9a3e6036ecaa // indirect
	golang.org/x/mobile v0.0.0-20260908204917-8b95e45f8d3e // indirect
	golang.org/x/mod v0.41.0 // indirect
	golang.org/x/sync v0.23.0
	golang.org/x/term v0.46.0
	golang.org/x/text v0.42.0
	golang.org/x/time v0.12.0
	golang.org/x/tools v0.50.0 // indirect
)

tool (
	golang.org/x/mobile/cmd/gobind
	golang.org/x/mobile/cmd/gomobile
)
