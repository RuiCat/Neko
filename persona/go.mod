module github.com/RuiCat/Neko/persona

go 1.25.0

require (
	github.com/RuiCat/Neko/store v0.0.0
)

replace (
	github.com/RuiCat/Neko/store => ../store
)
