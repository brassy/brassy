module github.com/tallica/music-server/desktop

go 1.27.0

require (
	github.com/coder/websocket v1.8.14
	github.com/rs/zerolog v1.34.0
	github.com/tallica/music-server v0.0.0
)

require (
	github.com/mattn/go-colorable v0.1.13 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace github.com/tallica/music-server => ../
