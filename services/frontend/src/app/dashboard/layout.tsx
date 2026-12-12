import { Sidebar } from '@/components/layout/Sidebar';
import { PrivacyProvider } from '@/components/privacy/Privacy';
import { LiveUpdates } from '@/components/session/LiveUpdates';
import { SessionGate } from '@/components/session/SessionGate';

export default function DashboardLayout({ children }: { children: React.ReactNode }) {
  return (
    <SessionGate>
      <LiveUpdates />
      <PrivacyProvider>
        <div className="flex min-h-screen flex-col md:flex-row">
          <Sidebar />
          <main className="flex min-w-0 flex-1 flex-col">{children}</main>
        </div>
      </PrivacyProvider>
    </SessionGate>
  );
}
