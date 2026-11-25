import { describe, expect, it } from "vitest";
import {
  type EmbedTokenizer,
  MAX_EMBED_TOKENS,
  truncateForEmbedding,
} from "../../src/external/embedding/truncate.js";

/** One token per whitespace-separated word; decode joins with spaces. */
class WordTokenizer implements EmbedTokenizer {
  encodeCalls: string[] = [];
  private vocab: string[] = [];
  encode(
    text: string,
    _pair: null,
    options: { add_special_tokens: boolean },
  ): number[] {
    expect(options.add_special_tokens).toBe(false);
    this.encodeCalls.push(text);
    return text
      .split(/\s+/)
      .filter((w) => w !== "")
      .map((w) => {
        this.vocab.push(w);
        return this.vocab.length - 1;
      });
  }
  decode(ids: number[]): string {
    return ids.map((id) => this.vocab[id]).join(" ");
  }
}

const words = (n: number): string =>
  Array.from({ length: n }, (_, i) => `w${i}`).join(" ");

describe("truncateForEmbedding", () => {
  it("caps at 1,024 tokens including [CLS]/[SEP]", () => {
    expect(MAX_EMBED_TOKENS).toBe(1024);
  });

  it("returns short text unchanged", () => {
    const text = words(10);
    expect(truncateForEmbedding(text, new WordTokenizer())).toBe(text);
  });

  it("keeps text that exactly fills the budget", () => {
    const text = words(MAX_EMBED_TOKENS - 2);
    expect(truncateForEmbedding(text, new WordTokenizer())).toBe(text);
  });

  it("cuts long text to maxTokens - 2 content tokens, keeping the head", () => {
    const out = truncateForEmbedding(words(5000), new WordTokenizer());
    const kept = out.split(" ");
    expect(kept).toHaveLength(MAX_EMBED_TOKENS - 2);
    expect(kept[0]).toBe("w0");
    expect(kept.at(-1)).toBe(`w${MAX_EMBED_TOKENS - 3}`);
  });

  it("honours a custom maxTokens", () => {
    const out = truncateForEmbedding(words(100), new WordTokenizer(), 12);
    expect(out).toBe(words(10));
  });

  it("does not tokenize more than 8 chars per token of a huge input", () => {
    const tok = new WordTokenizer();
    truncateForEmbedding("x".repeat(1_000_000), tok, 16);
    expect(tok.encodeCalls[0]).toHaveLength(16 * 8);
  });

  it("does not split a surrogate pair at the pre-cut boundary", () => {
    const tok = new WordTokenizer();
    // 7 ASCII chars then an emoji: the 8-char cut lands inside the pair.
    truncateForEmbedding("abcdefg😀", tok, 1);
    expect(tok.encodeCalls[0]).toBe("abcdefg");
  });
});
