// © 2024–2026 ĀYŌDÈ: Organization for the Advancement of Youth through Opportunities in Digital Education.
// SPDX-License-Identifier: MIT
//
// Licensed under the MIT License. See LICENSE in the repository root.
// https://ayode.institute

package registry

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchCatalogReadsNamesCreatorsAndPerTokenPrices(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":[
			{"id":"anthropic/claude-haiku-5.5","name":"Anthropic: Claude Haiku 5.5","pricing":{"prompt":"0.0000001","completion":"0.0000005","input_cache_read":"0.00000001","internal_reasoning":"0.0000002"}},
			{"id":"openai/gpt-6-luna","name":"GPT-6 Luna","owned_by":"openai","pricing":{"input":"0.0000002","output":"0.0000008","input_cache_read":"0.00000002"}}
		]}`))
	}))
	defer server.Close()
	page := fetchCatalog(server.URL)
	if len(page.prices) != 2 {
		t.Fatalf("prices = %+v, want two models", page.prices)
	}
	claude := page.prices["anthropic/claude-haiku-5.5"]
	if claude.name != "Claude Haiku 5.5" || claude.creator != "Anthropic" ||
		claude.input != 0.0000001 || claude.cached != 0.00000001 || claude.output != 0.0000005 ||
		claude.reasoning != 0.0000002 {
		t.Fatalf("OpenRouter catalog entry = %+v", claude)
	}
	luna := page.prices["openai/gpt-6-luna"]
	if luna.name != "GPT-6 Luna" || luna.creator != "openai" ||
		luna.input != 0.0000002 || luna.cached != 0.00000002 || luna.output != 0.0000008 {
		t.Fatalf("Vercel catalog entry = %+v", luna)
	}
}

func TestCatalogModelForReturnsCachedMetadata(t *testing.T) {
	done := make(chan struct{})
	close(done)
	catalogPages.Store("vercel", &catalogFetch{done: done, page: catalogPage{prices: map[string]price{
		"model-x": {input: 0.001, cached: 0.0001, output: 0.002, reasoning: 0.003, name: "Model X", creator: "openai"},
	}}})
	defer catalogPages.Delete("vercel")
	got, ok := CatalogModelFor("vercel", "model-x")
	if !ok {
		t.Fatal("CatalogModelFor did not find the cached entry")
	}
	if got.Name != "Model X" || got.Creator != "openai" ||
		got.InputCost != 0.001 || got.CachedCost != 0.0001 || got.OutputCost != 0.002 ||
		got.ReasoningCost != 0.003 {
		t.Fatalf("CatalogModelFor = %+v", got)
	}
	if _, ok := CatalogModelFor("vercel", "missing"); ok {
		t.Fatal("CatalogModelFor found a missing model")
	}
}
