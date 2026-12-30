module specpin.dev/specpin

go 1.22

require (
	go.yaml.in/yaml/v3 v3.0.6
	specpin.dev/specpin/wire v0.0.0
)

// wire/ is a module of its own, so that the server can import it without the
// CLI. Here it is always the folder next to this file.
replace specpin.dev/specpin/wire => ./wire
