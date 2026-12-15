import type { Metadata } from 'next';
import { plexMono, plexSans } from './fonts';
import './globals.css';
import { Providers } from '@/components/providers';
import { THEME_SCRIPT } from '@/components/theme/theme-script';

export const metadata: Metadata = {
  title: { default: 'UIGS: Unified Identity Graph System', template: '%s · UIGS' },
  description: 'See what every ID says about you, and where they disagree',
};

export default function RootLayout({ children }: { children: React.ReactNode }) {
  return (
    // The theme script changes the class on <html> before React hydrates.
    <html lang="en" className={`${plexSans.variable} ${plexMono.variable}`} suppressHydrationWarning>
      <head>
        <script dangerouslySetInnerHTML={{ __html: THEME_SCRIPT }} />
      </head>
      <body className="font-sans antialiased">
        <Providers>{children}</Providers>
      </body>
    </html>
  );
}
