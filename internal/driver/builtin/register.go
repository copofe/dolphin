package builtin

import (
	"dolphin/internal/driver"
	"dolphin/internal/driver/aliyun"
	"dolphin/internal/driver/baidu"
	"dolphin/internal/driver/elevenlabs"
	"dolphin/internal/driver/huawei"
	"dolphin/internal/driver/mimo"
	"dolphin/internal/driver/minimax"
	"dolphin/internal/driver/openai"
	"dolphin/internal/driver/tencent"
	"dolphin/internal/driver/volcengine"
	"dolphin/internal/upstream"
)

func RegisterAll(reg *driver.Registry, tr *upstream.Transport, tokens *upstream.TokenManager, cat *driver.CatalogStore) {
	reg.Register(aliyun.Driver{Transport: tr, Catalog: cat})
	reg.Register(minimax.Driver{Transport: tr, Catalog: cat})
	reg.Register(volcengine.Driver{Transport: tr, Catalog: cat})
	reg.Register(tencent.Driver{Transport: tr, Catalog: cat})
	reg.Register(baidu.Driver{Transport: tr, Tokens: tokens, Catalog: cat})
	reg.Register(huawei.Driver{Transport: tr, Tokens: tokens, Catalog: cat})
	reg.Register(mimo.Driver{Transport: tr, Catalog: cat})
	reg.Register(elevenlabs.Driver{Transport: tr, Catalog: cat})
	reg.Register(openai.Driver{Transport: tr, Catalog: cat, Compat: false})
	reg.Register(openai.Driver{Transport: tr, Catalog: cat, Compat: true})
}
