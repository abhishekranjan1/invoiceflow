import { BrowserRouter, Navigate, Route, Routes } from 'react-router-dom';
import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { useState } from 'react';
import { AuthProvider, RequireAuth } from './auth/AuthProvider';
import type { AuthClient } from './auth/client';
import { CallbackPage, SignInPage } from './auth/pages';
import { Layout } from './ui/Layout';
import { ToastProvider } from './ui/toast';
import { ErrorBoundary } from './ui/ErrorBoundary';
import { ApiError } from './lib/problem';
import { InvoicesPage } from './features/invoices/InvoicesPage';
import { InvoiceDetailPage } from './features/invoices/InvoiceDetailPage';
import { CustomersPage } from './features/customers/CustomersPage';
import { CustomerPage } from './features/customers/CustomerPage';
import { DisputesPage } from './features/disputes/DisputesPage';
import { DisputeDetailPage } from './features/disputes/DisputeDetailPage';
import { CollectionsPage } from './features/collections/CollectionsPage';

export function makeQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 15_000,
        refetchOnWindowFocus: false,
        // Client errors will not change on retry; network and 5xx errors get one more try.
        retry: (count, err) => !(err instanceof ApiError && err.status >= 400 && err.status < 500) && count < 1,
      },
    },
  });
}

export function App({ authClient, queryClient }: { authClient: AuthClient; queryClient?: QueryClient }) {
  const [qc] = useState(() => queryClient ?? makeQueryClient());
  return (
    <ErrorBoundary>
      <QueryClientProvider client={qc}>
        <ToastProvider>
          <BrowserRouter>
            <AuthProvider client={authClient}>
              <Routes>
                <Route path="/sign-in" element={<SignInPage />} />
                <Route path="/auth/callback" element={<CallbackPage />} />
                <Route element={<RequireAuth><Layout /></RequireAuth>}>
                  <Route index element={<Navigate to="/invoices" replace />} />
                  <Route path="/invoices" element={<InvoicesPage />} />
                  <Route path="/invoices/:id" element={<InvoiceDetailPage />} />
                  <Route path="/customers" element={<CustomersPage />} />
                  <Route path="/customers/:id" element={<CustomerPage />} />
                  <Route path="/disputes" element={<DisputesPage />} />
                  <Route path="/disputes/:id" element={<DisputeDetailPage />} />
                  <Route path="/collections" element={<CollectionsPage />} />
                  <Route path="*" element={<p className="py-10 text-center" data-testid="not-found">That page does not exist.</p>} />
                </Route>
              </Routes>
            </AuthProvider>
          </BrowserRouter>
        </ToastProvider>
      </QueryClientProvider>
    </ErrorBoundary>
  );
}
