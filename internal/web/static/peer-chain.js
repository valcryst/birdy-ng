(() => {
  const panels = document.querySelectorAll('[data-chain-panel]');
  if (!panels.length) return;
  const form = panels[0].closest('form');

  function syncPanel(panel) {
    const select = form.elements.namedItem(panel.dataset.chainPanel);
    const toggle = document.getElementById(`channel_${panel.dataset.peerChannel}`);
    const editableWithChannel = select?.hasAttribute('data-peer-channel');
    const visible = select?.value === 'chain' && !select.hidden;
    panel.hidden = !visible;
    panel.disabled = !visible || (toggle && toggle.value !== 'on')
      || (select.disabled && !editableWithChannel);
  }

  function declare(panel) {
    if (panel.disabled || panel.querySelector('[data-chain-locked]')) return;
    const family = panel.dataset.peerChannel;
    const box = form.querySelector(`input[name="channel"][value="${family}"]`);
    if (box && !box.disabled) box.checked = true;
  }

  panels.forEach((panel) => {
    const select = form.elements.namedItem(panel.dataset.chainPanel);
    select.addEventListener('change', () => {
      syncPanel(panel);
      if (select.value === 'chain') declare(panel);
    });
    panel.addEventListener('input', () => declare(panel));
    panel.addEventListener('change', () => declare(panel));
  });

  function syncPanels() {
    panels.forEach(syncPanel);
  }

  form.addEventListener('change', syncPanels);
  syncPanels();
})();
