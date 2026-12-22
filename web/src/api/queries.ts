import { useInfiniteQuery, useQuery } from '@tanstack/react-query';
import { api } from './client';
import type {
  Customer, CustomerList, Dispute, InvoiceList, InvoiceView, Me, Page, ReminderRow, InvoiceStatus, DisputeState, ReminderState,
} from './types';

export const keys = {
  me: ['me'] as const,
  invoices: (f: object) => ['invoices', f] as const,
  invoiceView: (id: string) => ['invoice-view', id] as const,
  customers: (q: string) => ['customers', q] as const,
  customer: (id: string) => ['customer', id] as const,
  customerInvoices: (id: string) => ['customer-invoices', id] as const,
  disputes: (state: string) => ['disputes', state] as const,
  dispute: (id: string) => ['dispute', id] as const,
  reminders: (state: string) => ['reminders', state] as const,
};

export function useMe(enabled: boolean) {
  return useQuery({ queryKey: keys.me, queryFn: () => api.get<Me>('/api/v1/me'), enabled, staleTime: 5 * 60_000 });
}

export interface InvoiceFilters {
  status?: InvoiceStatus | '';
  overdue?: boolean;
  customer_id?: string;
  number?: string;
}

export function useInvoices(filters: InvoiceFilters) {
  return useInfiniteQuery({
    queryKey: keys.invoices(filters),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) =>
      api.get<InvoiceList>('/api/v1/invoices', {
        query: { status: filters.status, overdue: filters.overdue ? true : undefined, customer_id: filters.customer_id, number: filters.number, limit: 25, cursor: pageParam },
        signal,
      }),
    getNextPageParam: (last) => last.next_cursor,
  });
}

export function useInvoiceView(id: string) {
  return useQuery({ queryKey: keys.invoiceView(id), queryFn: ({ signal }) => api.get<InvoiceView>(`/api/v1/invoice-view/${id}`, { signal }) });
}

export function useCustomers(q = '') {
  return useQuery({
    queryKey: keys.customers(q),
    queryFn: ({ signal }) => api.get<CustomerList>('/api/v1/customers', { query: { query: q, limit: 200 }, signal }),
  });
}

export function useCustomer(id: string) {
  return useQuery({ queryKey: keys.customer(id), queryFn: ({ signal }) => api.get<Customer>(`/api/v1/customers/${id}`, { signal }) });
}

export function useCustomerInvoices(id: string) {
  return useQuery({
    queryKey: keys.customerInvoices(id),
    queryFn: ({ signal }) => api.get<InvoiceList>('/api/v1/invoices', { query: { customer_id: id, limit: 200 }, signal }),
  });
}

export function useDisputes(state: DisputeState | '') {
  return useInfiniteQuery({
    queryKey: keys.disputes(state),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) =>
      api.get<Page<Dispute>>('/api/v1/disputes', { query: { state, limit: 25, cursor: pageParam }, signal }),
    getNextPageParam: (last) => last.next_cursor,
  });
}

/** The dispute and its ETag, which later changes send back as If-Match. */
export function useDispute(id: string) {
  return useQuery({
    queryKey: keys.dispute(id),
    queryFn: async ({ signal }) => {
      const r = await api.getWithEtag<Dispute>(`/api/v1/disputes/${id}`, { signal });
      return { dispute: r.data, etag: r.etag };
    },
  });
}

export function useReminders(state: ReminderState | '') {
  return useInfiniteQuery({
    queryKey: keys.reminders(state),
    initialPageParam: undefined as string | undefined,
    queryFn: ({ pageParam, signal }) =>
      api.get<Page<ReminderRow>>('/api/v1/reminders', { query: { state, limit: 25, cursor: pageParam }, signal }),
    getNextPageParam: (last) => last.next_cursor,
  });
}
