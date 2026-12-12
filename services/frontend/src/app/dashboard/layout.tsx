import { Sidebar } from '@/components/layout/Sidebar';
import { SessionGate } from '@/components/session/SessionGate';

export default function DashboardLayout({ children }: { children: React.ReactNode }) {
  return (
    <SessionGate>
      <div className="flex min-h-screen flex-col md:flex-row">
        <Sidebar />
        <main className="flex min-w-0 flex-1 flex-col">{children}</main>
      </div>
    </SessionGate>
  );
}
