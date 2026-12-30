// The stored theme goes on <html> before first paint (no flash). Mirrors theme.ts and looks.ts;
// "system" and the default looks set nothing.
try {
  var t = localStorage.getItem('wa-theme')
  if (t === 'dark' || t === 'light') document.documentElement.dataset.theme = t
  var me = localStorage.getItem('wa-me')
  var back = localStorage.getItem('wa-back')
  if (me === 'grey' || me === 'amber' || me === 'brown') document.documentElement.dataset.me = me
  if (back === 'dots' || back === 'glow' || back === 'plain') document.documentElement.dataset.back = back
  var dark = t === 'dark' || (t !== 'light' && window.matchMedia('(prefers-color-scheme: dark)').matches)
  document.querySelector('meta[name="theme-color"]').setAttribute('content', dark ? '#0b0b0c' : '#f7f5f1')
} catch (e) {}
