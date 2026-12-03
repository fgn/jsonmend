module github.com/fgn/jsonmend/bench

go 1.27.4

require (
	github.com/RealAlexandreAI/json-repair v0.0.19
	github.com/fgn/jsonmend v0.0.0
	github.com/kaptinlin/jsonrepair v0.4.10
)

require github.com/go-json-experiment/json v0.0.0-20260601182631-00ed12fed2a6 // indirect

replace github.com/fgn/jsonmend => ..
