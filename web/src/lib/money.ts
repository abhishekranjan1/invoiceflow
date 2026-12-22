export interface Money {
  amount: number;
  currency: string;
}

/** Number of minor-unit digits for a currency (2 for USD, 0 for JPY, 3 for KWD). */
export function minorDigits(currency: string): number {
  return new Intl.NumberFormat('en', { style: 'currency', currency }).resolvedOptions().maximumFractionDigits ?? 2;
}

/** Formats whole minor units with Intl. Never goes through floating point arithmetic on the amount. */
export function formatMoney(m: Money, locale?: string): string {
  const digits = minorDigits(m.currency);
  const sign = m.amount < 0 ? '-' : '';
  const abs = Math.abs(m.amount);
  const major = digits === 0 ? String(abs) : `${Math.floor(abs / 10 ** digits)}.${String(abs % 10 ** digits).padStart(digits, '0')}`;
  // Intl.NumberFormat accepts a decimal string and formats it exactly.
  const text = new Intl.NumberFormat(locale, { style: 'currency', currency: m.currency }).format(major as unknown as number);
  return sign + text;
}

/** Parses what a person typed ("1,250.50") into minor units, or null when it is not a valid amount. */
export function parseMinor(input: string, currency: string): number | null {
  const digits = minorDigits(currency);
  const cleaned = input.trim().replace(/,/g, '');
  const re = digits === 0 ? /^\d+$/ : new RegExp(`^\\d+(\\.\\d{1,${digits}})?$`);
  if (!re.test(cleaned)) return null;
  const [whole = '0', frac = ''] = cleaned.split('.');
  return Number(whole) * 10 ** digits + Number(frac.padEnd(digits, '0') || '0');
}

/** Sums money per currency; amounts in different currencies are never mixed. */
export function sumByCurrency(items: Money[]): Money[] {
  const totals = new Map<string, number>();
  for (const m of items) totals.set(m.currency, (totals.get(m.currency) ?? 0) + m.amount);
  return [...totals].map(([currency, amount]) => ({ currency, amount }));
}
