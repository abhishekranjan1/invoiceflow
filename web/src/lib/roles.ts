export type Role = 'finance' | 'collections_agent' | 'viewer' | 'admin';

export interface Permissions {
  /** Open a dispute, add notes, start review, resolve. */
  canManageDisputes: boolean;
  canRecordPayments: boolean;
  /** The collections run-now button. */
  canRunReminders: boolean;
}

/** What the UI offers for a role set. The services enforce this again; the UI only hides what would be refused. */
export function permissionsFor(roles: readonly string[] | undefined): Permissions {
  const has = (r: Role) => roles?.includes(r) ?? false;
  const admin = has('admin');
  const finance = has('finance');
  return {
    canManageDisputes: admin || finance,
    canRecordPayments: admin || finance,
    canRunReminders: admin,
  };
}
