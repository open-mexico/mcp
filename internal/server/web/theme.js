try {
  const s = localStorage.getItem('color-scheme');
  if (s === 'light' || s === 'dark') {
    const meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) meta.content = s;
  }
} catch {
  // Ignore storage access errors in restricted privacy modes.
}
