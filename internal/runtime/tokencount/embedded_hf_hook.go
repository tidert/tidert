package tokencount

// countEmbeddedHF is the extension point for the embedded-HF-tokenizer families
// (deepseek/glm/qwen/mimo). It is wired up only in localtok builds (where the
// daulet backend exists); otherwise it stays nil and Count falls through to the
// download path. Returns (count, matched, err): matched=false means no embedded
// family covers this model.
var countEmbeddedHF func(model, text string, cache *countCache) (int, bool, error)
