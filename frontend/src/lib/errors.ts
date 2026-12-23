/** The message of an error a binding call (or anything else) rejected with. */
export function errorText(e: unknown): string {
  return e instanceof Error ? e.message : String(e);
}
