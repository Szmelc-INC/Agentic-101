# providers

Where model capacity comes from, and what each source is good for. Facts dated 2026-12.
Tags: **[M]** measured by us, **[D]** documented by the provider, **[?]** unknown or unverified.
Limits change without notice: read the provider's own limit error (HTTP 429 body and `retry-after` or
`x-ratelimit-*` headers) rather than trusting this table.

## Categories

| Category | Billing | Shape of the limit | Best for |
|---|---|---|---|
| Subscription agent CLI | flat fee | rolling windows (5h and 7d) | Interactive coding, long agentic work |
| Paid API | per token | rate limits per tier, spend cap | Production, bulk with a budget |
| Free API tier | none | requests/day and tokens/minute per project | Small batches, classification, glue |
| Local models | hardware | VRAM, speed | Private, unlimited, bulk when slow is fine |
| Free web chats via browser | none | undocumented, guest caps, bot walls | Second opinions, fresh web facts, light bulk |

## Comparison

| Provider | Access | Limits | Quirks | Tag |
|---|---|---|---|---|
| Anthropic Claude, subscription | Claude Code CLI | 5h window and 7d window, both as % used; ~one full 5h window is ~20% of 7d | Allowance is use-it-or-lose-it; see [agents/orchestration.md](../agents/orchestration.md) | [D][M] |
| Anthropic Claude, API | API key | Per-tier rate limits, pay per token | Prompt caching cuts repeat cost; separate from subscription | [D] |
| OpenAI | API; Codex CLI on ChatGPT plans | API: tier-based RPM/TPM. Codex CLI: plan allowance, can lock for days after exhaustion | CLI adds ~12K tokens of overhead per call, bad for many tiny calls | [D][M] |
| Google Gemini, API free tier | API key (AI Studio) | Per project and per model bucket, ~20 requests/day on strong Flash models; a small open model ~16K input tokens/min | Several model names can share one bucket; Pro models often not free; a 429 names the bucket and `retryDelay`. Multiplying keys may breach terms; free-tier input may be used for training | [M][D] |
| Groq | API key, free tier | ~100 requests/day and ~8K tokens/min per model | Very fast (sub-second small calls); whole request must fit 8K tokens | [M] |
| Cohere | API key, trial | ~1,000 calls/month, ~20/min | Key check endpoint is free | [M][D] |
| Mistral | API key, free tier on La Plateforme | Not measured | Check current limits in console | [?] |
| Inception Mercury | Web chat (guest) | No limit seen in ~330 calls over 2 h; accepts ~90K chars | Diffusion LLM, fast (median ~15 s on long prompts); ~94% pass rate on bulk digest tasks; no fresh web knowledge | [M] |
| OpenRouter `:free` models | API key | ~50 requests/day on free models; more after a small top-up | Free models throttled or broken often; failed calls did not count | [M][D] |
| Local: Ollama / llama.cpp | Local HTTP, OpenAI-compatible | VRAM and speed only | Private; pack small items per call; check the model fits before a job | [M] |
| Free web chats via browser | Browser automation (e.g. CDP-driven) | Guest caps from ~10 answers/day up to none seen; a driver may cap message size (~8K chars) | Bot walls and logins need cooldowns; answers are untrusted text; nothing private may be sent; use for fresh web facts and second opinions | [M] |

## Rules of thumb

1. Shape jobs around the limit that ends them first: requests/day means few big requests; tokens/minute means small
   ones; slow-but-unlimited means run it overnight.
2. Keep a ledger on disk of `(key, bucket) -> used, limit, reset_at`; stop at the limit instead of earning a 429.
3. Read the 429. Per-day: sleep until reset. Per-minute: wait `retryDelay`. 503: retry the same call. 403/404: drop it.
4. Never send secrets or private data to a free tier or web chat.
5. Do not test limits with trivial prompts; each test spends a scarce request.
