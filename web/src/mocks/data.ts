import type { Customer, Dispute, Invoice, ReminderRow } from '../api/types';

const pad = (s: string) => s.padEnd(26, '0');
export const ids = {
  atlas: `cus_${pad('ATLAS')}`,
  birch: `cus_${pad('BIRCH')}`,
  cedar: `cus_${pad('CEDAR')}`,
  invOverdue: `inv_${pad('1042')}`,
  invDisputed: `inv_${pad('1043')}`,
  invPartial: `inv_${pad('1044')}`,
  invPaid: `inv_${pad('1045')}`,
  invFlaky: `inv_${pad('1050')}`,
  dispute: `dsp_${pad('D1')}`,
};

const money = (amount: number, currency = 'USD') => ({ amount, currency });
const line = (description: string, quantity: number, unit: number, currency = 'USD') => ({
  description, quantity, unit_price: money(unit, currency), amount: money(unit * quantity, currency),
});

export function seedCustomers(): Customer[] {
  return [
    { id: ids.atlas, name: 'Atlas Supply', email: 'ap@atlas.example', created_at: '2026-01-10T09:00:00Z' },
    { id: ids.birch, name: 'Birch & Co', email: 'billing@birch.example', created_at: '2026-02-02T09:00:00Z' },
    { id: ids.cedar, name: 'Cedar Labs', created_at: '2026-03-15T09:00:00Z' },
  ];
}

function invoice(p: Partial<Invoice> & Pick<Invoice, 'id' | 'customer_id' | 'number'>): Invoice {
  const lines = p.lines ?? [line('Consulting', 10, 48000)];
  const total = lines.reduce((s, l) => s + l.unit_price.amount * l.quantity, 0);
  const paid = (p.payments ?? []).reduce((s, x) => s + x.amount.amount, 0);
  const credited = (p.credits ?? []).reduce((s, x) => s + x.amount.amount, 0);
  return {
    status: 'open', issue_date: '2026-11-01', due_date: '2026-12-01', currency: 'USD', payments: [], credits: [], overdue: false,
    created_at: '2026-11-01T08:00:00Z', ...p, lines,
    total: money(total, p.currency ?? 'USD'), balance: money(total - paid - credited, p.currency ?? 'USD'),
  };
}

export function seedInvoices(): Invoice[] {
  const list: Invoice[] = [
    invoice({ id: ids.invOverdue, customer_id: ids.atlas, number: 'INV-1042', overdue: true, lines: [line('Warehouse racking', 4, 120000), line('Installation', 1, 90000)] }),
    invoice({ id: ids.invDisputed, customer_id: ids.atlas, number: 'INV-1043', overdue: true, due_date: '2026-11-20', lines: [line('Pallet jacks', 6, 45000)] }),
    invoice({
      id: ids.invPartial, customer_id: ids.birch, number: 'INV-1044', status: 'partially_paid', overdue: true, due_date: '2026-11-25',
      payments: [{ id: `pay_${pad('P1')}`, amount: money(100000), paid_at: '2026-11-28T10:30:00Z' }],
    }),
    invoice({ id: ids.invPaid, customer_id: ids.birch, number: 'INV-1045', status: 'paid', due_date: '2026-11-10', lines: [line('Support plan', 1, 250000)],
      payments: [{ id: `pay_${pad('P2')}`, amount: money(250000), paid_at: '2026-11-09T10:30:00Z' }] }),
    invoice({ id: ids.invFlaky, customer_id: ids.cedar, number: 'INV-1050', due_date: '2027-01-15', lines: [line('Audit', 2, 150000, 'EUR')], currency: 'EUR' }),
  ];
  // Enough filler invoices to exercise keyset pagination (25 per page).
  for (let i = 0; i < 30; i++) {
    list.push(invoice({ id: `inv_${pad(`F${i}`)}`, customer_id: [ids.atlas, ids.birch, ids.cedar][i % 3]!, number: `INV-${2000 + i}`, due_date: '2027-02-01' }));
  }
  return list;
}

export function seedDisputes(): Dispute[] {
  return [
    {
      id: ids.dispute, invoice_id: ids.invDisputed, reason: 'Two pallet jacks arrived damaged.', amount: money(90000), state: 'open',
      notes: [{ id: 'n1', text: 'Customer sent photos.', author: 'Dana Finance', created_at: '2026-11-22T14:00:00Z' }],
      opened_by: 'Dana Finance', created_at: '2026-11-22T13:00:00Z', updated_at: '2026-11-22T14:00:00Z',
    },
  ];
}

export function seedReminders(): ReminderRow[] {
  return [
    { id: 'r1', invoice_id: ids.invOverdue, step: 1, due_at: '2026-12-02T09:00:00Z', state: 'sent' },
    { id: 'r2', invoice_id: ids.invOverdue, step: 2, due_at: '2026-12-09T09:00:00Z', state: 'suppressed', suppression_reason: 'outside_business_hours', resume_at: '2026-12-10T09:00:00Z' },
    { id: 'r3', invoice_id: ids.invOverdue, step: 3, due_at: '2026-12-16T09:00:00Z', state: 'scheduled' },
    { id: 'r4', invoice_id: ids.invDisputed, step: 1, due_at: '2026-11-21T09:00:00Z', state: 'suppressed', suppression_reason: 'disputed' },
    { id: 'r5', invoice_id: ids.invPartial, step: 1, due_at: '2026-11-26T09:00:00Z', state: 'sent' },
  ];
}
