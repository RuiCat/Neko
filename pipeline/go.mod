module github.com/RuiCat/Neko/pipeline

go 1.25.0

require (
	github.com/RuiCat/Neko/neko v0.0.0
	github.com/RuiCat/Neko/persona v0.0.0
	github.com/RuiCat/Neko/store v0.0.0
)

replace (
	github.com/RuiCat/Neko/neko => ../neko
	github.com/RuiCat/Neko/persona => ../persona
	github.com/RuiCat/Neko/store => ../store
)
