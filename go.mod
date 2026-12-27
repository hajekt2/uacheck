module ua1.dev/uacheck

go 1.27.0

toolchain go1.27.2

require (
	github.com/klippa-app/go-pdfium v1.21.3
	github.com/pdfcpu/pdfcpu v0.16.2
	github.com/tetratelabs/wazero v1.12.0
	golang.org/x/text v0.42.0
)

require (
	github.com/clipperhouse/uax29/v2 v2.7.0 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/hhrutter/tiff v1.0.7 // indirect
	github.com/jolestar/go-commons-pool/v2 v2.1.2 // indirect
	github.com/mattn/go-runewidth v0.0.30 // indirect
	github.com/xdg-go/stringprep v1.0.4 // indirect
	go.yaml.in/yaml/v3 v3.0.5 // indirect
	golang.org/x/crypto v0.57.0 // indirect
	golang.org/x/image v0.46.0 // indirect
	golang.org/x/sys v0.48.0 // indirect
)

replace github.com/pdfcpu/pdfcpu => github.com/hajekt2/pdfcpu v0.16.3-0.20261115232744-c748b62b24ef
