/** The admin API contract this client was written against. */
export const CLIENT_CONTRACT = "0.5";

/**
 * How a server's contract relates to the client's:
 * - "match": same major and minor.
 * - "minor": same major, different minor. The admin warns and keeps working.
 * - "major": a different major, a pre-1.0 minor difference (pre-1.0 minors
 *   may break), or an unreadable version. The admin blocks.
 */
export type ContractFit = "match" | "minor" | "major";

export function compareContract(server: string, client: string = CLIENT_CONTRACT): ContractFit {
  const s = parse(server);
  const c = parse(client);
  if (s === null || c === null) return "major";
  if (s.major !== c.major) return "major";
  if (s.minor === c.minor) return "match";
  return s.major === 0 ? "major" : "minor";
}

function parse(v: string): { major: number; minor: number } | null {
  const m = /^(\d+)\.(\d+)$/.exec(v);
  if (m === null) return null;
  return { major: Number(m[1]), minor: Number(m[2]) };
}
