import type { InvoiceComponents, DisputeComponents, CollectionsComponents, GatewayComponents } from './schema';

type I = InvoiceComponents['schemas'];
type D = DisputeComponents['schemas'];
type C = CollectionsComponents['schemas'];
type G = GatewayComponents['schemas'];

export type Invoice = I['Invoice'];
export type InvoiceStatus = I['InvoiceStatus'];
export type InvoiceList = I['InvoiceList'];
export type Customer = I['Customer'];
export type CustomerList = I['CustomerList'];
export type RecordPaymentRequest = I['RecordPaymentRequest'];

export type Dispute = D['Dispute'];
export type DisputeState = Dispute['state'];
export type DisputeStatus = D['DisputeStatus'];
export type OpenDisputeRequest = D['OpenDisputeRequest'];
export type ResolveRequest = D['ResolveRequest'];

export type Reminder = C['Reminder'];
export type ReminderState = C['ReminderState'];
export type ReminderList = C['ReminderList'];
export type RunResult = C['RunResult'];

export type Me = G['Me'];

/** A gateway section: either its data or the marker that it could not be loaded. */
export type Section<T> = { state: 'ok'; data: T } | { state: 'unavailable'; data?: undefined };

export interface InvoiceView {
  invoice: Invoice;
  customer: Section<Customer>;
  dispute: Section<DisputeStatus>;
  reminders: Section<ReminderList>;
}

/** GET /api/v1/reminders items: a Reminder plus its invoice. */
export type ReminderRow = Reminder & { invoice_id: string };

export interface Page<T> {
  items: T[];
  next_cursor?: string;
}
