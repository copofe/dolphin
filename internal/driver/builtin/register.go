package builtin

import (
	"voice-gateway/internal/driver"
	"voice-gateway/internal/driver/aliyun"
	"voice-gateway/internal/driver/baidu"
	"voice-gateway/internal/driver/huawei"
	"voice-gateway/internal/driver/mimo"
	"voice-gateway/internal/driver/minimax"
	"voice-gateway/internal/driver/openai"
	"voice-gateway/internal/driver/tencent"
	"voice-gateway/internal/driver/volcengine"
	"voice-gateway/internal/upstream"
)

func RegisterAll(reg *driver.Registry, tr *upstream.Transport, tokens *upstream.TokenManager, cat *driver.CatalogStore) {
	reg.Register(aliyun.Driver{Transport: tr, Catalog: cat})
	reg.Register(minimax.Driver{Transport: tr, Catalog: cat})
	reg.Register(volcengine.Driver{Transport: tr, Catalog: cat})
	reg.Register(tencent.Driver{Transport: tr, Catalog: cat})
	reg.Register(baidu.Driver{Transport: tr, Tokens: tokens, Catalog: cat})
	reg.Register(huawei.Driver{Transport: tr, Tokens: tokens, Catalog: cat})
	reg.Register(mimo.Driver{Transport: tr, Catalog: cat})
	reg.Register(openai.Driver{Transport: tr, Catalog: cat, Compat: false})
	reg.Register(openai.Driver{Transport: tr, Catalog: cat, Compat: true})
}
