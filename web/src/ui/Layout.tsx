import { NavLink, Outlet } from 'react-router-dom';
import { useAuth, useSession } from '../auth/AuthProvider';

const links = [
  { to: '/invoices', label: 'Invoices' },
  { to: '/customers', label: 'Customers' },
  { to: '/disputes', label: 'Disputes' },
  { to: '/collections', label: 'Collections' },
];

export function Layout() {
  const { signOut } = useAuth();
  const { me } = useSession();
  return (
    <div className="min-h-screen flex flex-col">
      <a href="#main" className="sr-only focus:not-sr-only focus:absolute focus:z-50 focus:bg-white focus:p-2">Skip to content</a>
      <header className="border-b border-line bg-card">
        <div className="mx-auto max-w-6xl px-4 py-3 flex flex-wrap items-center gap-x-6 gap-y-2">
          <span className="font-heading text-xl text-teal-dark">InvoiceFlow</span>
          <nav aria-label="Main" className="flex flex-wrap gap-1 flex-1">
            {links.map((l) => (
              <NavLink
                key={l.to}
                to={l.to}
                className={({ isActive }) =>
                  `px-3 py-1.5 rounded-md text-sm no-underline ${isActive ? 'bg-teal text-white' : 'text-ink hover:bg-[#f1ede1]'}`
                }
              >
                {l.label}
              </NavLink>
            ))}
          </nav>
          <div className="flex items-center gap-3 text-sm">
            <span data-testid="whoami" className="text-ink-soft">
              {me.name ?? me.email ?? me.user_id}
              <span className="ml-2" data-testid="roles">({me.roles.join(', ')})</span>
            </span>
            <button type="button" className="btn-secondary" data-testid="sign-out" onClick={signOut}>Sign out</button>
          </div>
        </div>
      </header>
      <main id="main" className="mx-auto max-w-6xl w-full px-4 py-6 flex-1">
        <Outlet />
      </main>
    </div>
  );
}
