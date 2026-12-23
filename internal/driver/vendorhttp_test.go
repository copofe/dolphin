package driver

import "testing"

func TestResolveRegionEndpoint(t *testing.T) {
	m := Manifest{
		DefaultEndpoint: "https://default.example.com",
		Regions: []RegionOption{
			{ID: "cn-beijing", Endpoint: "https://bj.example.com"},
			{ID: "ap-southeast-1", Endpoint: "https://sg.example.com"},
		},
	}

	cases := []struct {
		name          string
		region        string
		customBaseURL string
		modelEndpoint string
		want          string
	}{
		{
			name:   "region base without model or custom",
			region: "ap-southeast-1",
			want:   "https://sg.example.com",
		},
		{
			name: "fallback to default endpoint when region unmatched",
			want: "https://default.example.com",
		},
		{
			name:          "relative model endpoint joins region base",
			region:        "ap-southeast-1",
			modelEndpoint: "/v1/tts",
			want:          "https://sg.example.com/v1/tts",
		},
		{
			name:          "absolute model endpoint overrides region base",
			region:        "ap-southeast-1",
			modelEndpoint: "https://tsn.baidu.com/text2audio",
			want:          "https://tsn.baidu.com/text2audio",
		},
		{
			name:          "custom base overrides absolute model endpoint",
			region:        "cn-beijing",
			customBaseURL: "http://127.0.0.1:9000",
			modelEndpoint: "https://tsn.baidu.com/text2audio",
			want:          "http://127.0.0.1:9000",
		},
		{
			name:          "custom base joins relative model endpoint",
			region:        "cn-beijing",
			customBaseURL: "https://proxy.example.com/gw",
			modelEndpoint: "/v1/tts",
			want:          "https://proxy.example.com/gw/v1/tts",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveRegionEndpoint(m, tc.region, tc.customBaseURL, tc.modelEndpoint)
			if got != tc.want {
				t.Fatalf("ResolveRegionEndpoint() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestModelSupportsRegion(t *testing.T) {
	if !ModelSupportsRegion(ModelSpec{}, "ap-southeast-1") {
		t.Fatal("empty model regions should support all regions")
	}
	spec := ModelSpec{Regions: []string{"cn-beijing"}}
	if !ModelSupportsRegion(spec, "") {
		t.Fatal("empty provider region should not filter out model")
	}
	if !ModelSupportsRegion(spec, "cn-beijing") {
		t.Fatal("matching region should be supported")
	}
	if ModelSupportsRegion(spec, "ap-southeast-1") {
		t.Fatal("non-matching region should not be supported")
	}
}
