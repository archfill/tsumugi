/**
 * Caps the text fed to BGE-M3 so one long input cannot inflate the worker's
 * memory for the rest of the process lifetime.
 *
 * Why a cap at all: bge-m3 accepts up to 8,192 tokens, and attention memory
 * grows with the square of the sequence length. onnxruntime-node's CPU arena
 * keeps the peak allocation after the call returns, so a single 7k-char input
 * left tsumugi-server ~2GB larger until restart. Measured locally (int8, RSS
 * delta that stays after a following short call): 512 tok +34MB,
 * 1,024 tok +128MB, 2,048 tok +690MB, 4,096 tok +2.3GB.
 *
 * Why 1,024 tokens: the retained memory stays around +130MB, and it still
 * covers >99% of observations whole (p99 is ~2,100 chars, and Japanese/English
 * prose measured ~2.8 chars per token, so ~2,800 chars fit). Longer texts are
 * represented by their head, which is where captures put the gist anyway.
 *
 * Why the tokenizer instead of a character count: chars per token vary a lot
 * by language and content (prose vs. code vs. symbols), so a char limit is
 * either too loose for the memory goal or too strict for normal text.
 *
 * Only the embedding input is cut. The stored `content` is never changed.
 */

/** Hard cap on tokens per embedding input, including [CLS] and [SEP]. */
export const MAX_EMBED_TOKENS = 1024;

/**
 * Cheap pre-cut before tokenizing (maxTokens × this many chars), so a
 * pathological multi-MB input does not cost a full tokenization. 8 chars per
 * token is far above anything measured (~2.8–3.1), so this never cuts text
 * the token cap would have kept.
 */
const MAX_CHARS_PER_TOKEN = 8;

/** The slice of the @xenova/transformers tokenizer API this module uses. */
export interface EmbedTokenizer {
  encode(
    text: string,
    textPair: null,
    options: { add_special_tokens: boolean },
  ): number[];
  decode(ids: number[], options?: { skip_special_tokens?: boolean }): string;
}

/** Number of special tokens the model adds around one sequence ([CLS], [SEP]). */
const SPECIAL_TOKENS = 2;

function cutChars(text: string, maxChars: number): string {
  if (text.length <= maxChars) return text;
  let cut = text.slice(0, maxChars);
  // Do not leave half of a surrogate pair at the end.
  const last = cut.charCodeAt(cut.length - 1);
  if (last >= 0xd800 && last <= 0xdbff) cut = cut.slice(0, -1);
  return cut;
}

/**
 * Returns `text` unchanged when it fits in `maxTokens` (special tokens
 * included); otherwise returns the decoded first `maxTokens - 2` content
 * tokens, so the model still sees a well-formed [CLS] … [SEP] sequence.
 */
export function truncateForEmbedding(
  text: string,
  tokenizer: EmbedTokenizer,
  maxTokens: number = MAX_EMBED_TOKENS,
): string {
  const contentBudget = maxTokens - SPECIAL_TOKENS;
  const preCut = cutChars(text, maxTokens * MAX_CHARS_PER_TOKEN);
  const ids = tokenizer.encode(preCut, null, { add_special_tokens: false });
  if (ids.length <= contentBudget) return preCut;
  return tokenizer.decode(ids.slice(0, contentBudget), {
    skip_special_tokens: true,
  });
}
