for (const fieldset of document.querySelectorAll('fieldset[data-project-picker]')) {
  const tools = fieldset.querySelector('[data-picker-tools]');
  const search = fieldset.querySelector('input[type=search]');
  const all = fieldset.querySelector('input[data-select-all]');
  const allLabel = all.closest('label');
  const allText = fieldset.querySelector('[data-select-all-text]');
  const count = fieldset.querySelector('[data-selected-count]');
  const empty = fieldset.querySelector('[data-no-match]');
  const rows = [...fieldset.querySelectorAll('[data-project]')];
  const boxes = rows.map((row) => row.querySelector('input[name=namespace]'));
  const visible = () => boxes.filter((box, i) => !rows[i].hidden);
  const sync = () => {
    const shown = visible();
    const checked = shown.filter((box) => box.checked).length;
    all.checked = shown.length > 0 && checked === shown.length;
    all.indeterminate = checked > 0 && checked < shown.length;
    allText.textContent = search.value.trim() ? fieldset.dataset.selectTheseLabel : fieldset.dataset.selectAllLabel;
    allLabel.hidden = shown.length === 0;
    empty.hidden = shown.length > 0;
    count.textContent = fieldset.dataset.selectedPattern
      .replace('{selected}', boxes.filter((box) => box.checked).length)
      .replace('{total}', boxes.length);
  };
  search.addEventListener('input', () => {
    const terms = search.value.toLowerCase().split(/\s+/).filter(Boolean);
    rows.forEach((row) => {
      const name = row.dataset.project.toLowerCase();
      row.hidden = !terms.every((term) => name.includes(term));
    });
    sync();
  });
  all.addEventListener('change', () => {
    for (const box of visible()) box.checked = all.checked;
    sync();
  });
  for (const box of boxes) box.addEventListener('change', sync);
  tools.hidden = false;
  sync();
}
