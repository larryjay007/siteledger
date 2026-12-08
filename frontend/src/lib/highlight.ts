/** A piece of page text, and whether it is the quoted passage. */
export interface TextPiece {
  text: string
  match: boolean
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
}

/**
 * Splits page text around the first place the quote appears, so the quote can be shown
 * highlighted. The match ignores case and differences in spacing, because the text was read
 * from a table and the model may have copied it with different spacing. If the quote cannot
 * be found, the whole text is returned unmarked.
 */
export function splitAroundQuote(text: string, quote: string): TextPiece[] {
  const words = quote.trim().split(/\s+/).filter(Boolean)
  if (words.length === 0) return [{ text, match: false }]
  const pattern = new RegExp(words.map(escapeRegExp).join('\\s+'), 'i')
  const found = pattern.exec(text)
  if (found === null) return [{ text, match: false }]
  const pieces: TextPiece[] = []
  if (found.index > 0) pieces.push({ text: text.slice(0, found.index), match: false })
  pieces.push({ text: found[0], match: true })
  const end = found.index + found[0].length
  if (end < text.length) pieces.push({ text: text.slice(end), match: false })
  return pieces
}
