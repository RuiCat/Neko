module github.com/RuiCat/Neko/cmd

go 1.25.0

require github.com/modelcontextprotocol/go-sdk v1.6.0

require (
	github.com/RuiCat/Neko/config v0.0.0
	github.com/RuiCat/Neko/neko v0.0.0
	github.com/RuiCat/Neko/persona v0.0.0
	github.com/RuiCat/Neko/pipeline v0.0.0
	github.com/RuiCat/Neko/runtime v0.0.0
	github.com/RuiCat/Neko/store v0.0.0
)

require (
	github.com/coder/websocket v1.8.14 // indirect
	github.com/google/jsonschema-go v0.4.3 // indirect
	github.com/segmentio/asm v1.1.3 // indirect
	github.com/segmentio/encoding v0.5.4 // indirect
	github.com/yosida95/uritemplate/v3 v3.0.2 // indirect
	golang.org/x/oauth2 v0.35.0 // indirect
	golang.org/x/sys v0.41.0 // indirect
)

replace (
	github.com/RuiCat/Neko/config => ../config
	github.com/RuiCat/Neko/neko => ../neko
	github.com/RuiCat/Neko/persona => ../persona
	github.com/RuiCat/Neko/pipeline => ../pipeline
	github.com/RuiCat/Neko/runtime => ../runtime
	github.com/RuiCat/Neko/store => ../store
)
