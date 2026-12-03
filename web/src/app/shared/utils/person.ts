/**
 * GITS-32: one way to show people everywhere in jynko — "Name <email>", or just the email when no
 * distinct display name is known. Mirrors `pr.FormatPerson` on the server.
 */
export function personLabel(name: string | null | undefined, email: string | null | undefined): string {
  const n = (name ?? '').replace(/[<>]/g, '').replace(/\s+/g, ' ').trim();
  const e = (email ?? '').trim();
  if (!n || n.toLowerCase() === e.toLowerCase()) return e;
  if (!e) return n;
  return `${n} <${e}>`;
}

/** Fields a PR / comment / review carries for attribution (actor + optional person it acts for). */
export interface Attributed {
  /** Authenticated account that performed the action (a trusted agent when `onBehalfOfEmail` is set). */
  actorEmail: string;
  name?: string | null;
  onBehalfOfEmail?: string | null;
}

/** The person an action is shown as: the on-behalf-of person, else the actor. */
export function attributedLabel(a: Attributed): string {
  return personLabel(a.name, a.onBehalfOfEmail || a.actorEmail);
}

/** Hover text revealing the agent account when an action was made on someone's behalf. */
export function attributedTitle(a: Attributed): string {
  const label = attributedLabel(a);
  if (a.onBehalfOfEmail && a.actorEmail && a.onBehalfOfEmail.toLowerCase() !== a.actorEmail.toLowerCase()) {
    return `${label} (via ${a.actorEmail})`;
  }
  return label;
}
