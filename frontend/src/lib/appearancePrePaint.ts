export const APPEARANCE_PREPAINT_MARKER = '<!-- fishtool:appearance-prepaint -->';
export const THEME_STORAGE_KEY = 'fishtool.v3.theme';
export const ACCENT_STORAGE_KEY = 'fishtool.v3.accent';
export const FONT_SIZE_STORAGE_KEY = 'fishtool.v3.fontSize';
export const THEME_META_COLOR = { light: '#f5f6f8', dark: '#090a0d' } as const;

export function appearancePrePaintScript(): string {
  const code = `(function(){try{var d=document.documentElement;var t=localStorage.getItem(${JSON.stringify(THEME_STORAGE_KEY)});if(t!=='light'&&t!=='dark'){t=window.matchMedia&&window.matchMedia('(prefers-color-scheme: dark)').matches?'dark':'light';}d.setAttribute('data-theme',t);if(t==='dark'){d.classList.add('dark');}else{d.classList.remove('dark');}var m=document.querySelector('meta[name="theme-color"]');if(m){m.setAttribute('content',t==='dark'?'#090a0d':'#f5f6f8');}var a=localStorage.getItem(${JSON.stringify(ACCENT_STORAGE_KEY)});if(a==='cobalt'||a==='indigo'){d.setAttribute('data-accent',a);}var f=localStorage.getItem(${JSON.stringify(FONT_SIZE_STORAGE_KEY)});if(f==='compact'||f==='default'||f==='comfortable'){d.setAttribute('data-font-size',f);}}catch(_){}})();`;
  return `<script>${code}</script>`;
}
