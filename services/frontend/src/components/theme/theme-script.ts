/**
 * Runs before the first paint, so a dark-mode visitor never sees a light flash.
 * Kept as a string because it has to be inline in <head>: a deferred script runs
 * after the first paint, which is exactly the flash it exists to prevent.
 */
export const THEME_SCRIPT = `(function(){try{var s=localStorage.getItem('uigs-theme');var d=s?s==='dark':window.matchMedia('(prefers-color-scheme: dark)').matches;var r=document.documentElement;if(d){r.classList.add('dark');}r.style.colorScheme=d?'dark':'light';}catch(e){}})();`;
