import localFont from 'next/font/local';

/**
 * The app's two typefaces, shipped with the app.
 *
 * These were next/font/google until a Vercel build failed on a module-not-found for
 * the generated font CSS: next/font downloads the files from Google at build time, so
 * a blocked or flaky request fails the whole build even though nothing in the app
 * changed. The files here are the same latin woff2 files Google serves for IBM Plex
 * Sans 400-600 and IBM Plex Mono 400/500, so the type is unchanged; the build no
 * longer needs the network.
 */
export const plexSans = localFont({
  src: './fonts/ibm-plex-sans-latin.woff2',
  weight: '400 600',
  style: 'normal',
  display: 'swap',
  variable: '--font-plex-sans',
});

export const plexMono = localFont({
  src: [
    { path: './fonts/ibm-plex-mono-400.woff2', weight: '400', style: 'normal' },
    { path: './fonts/ibm-plex-mono-500.woff2', weight: '500', style: 'normal' },
  ],
  display: 'swap',
  variable: '--font-plex-mono',
});
