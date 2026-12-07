package catalog

import "embed"

//go:embed *.yaml
var Embedded embed.FS
