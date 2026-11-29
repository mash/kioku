for (const fieldset of document.querySelectorAll('fieldset[data-project-picker]')) {
  const tools = fieldset.querySelector('[data-picker-tools]');
  const search = fieldset.querySelector('input[type=search]');
  const all = fieldset.querySelector('input[data-select-all]');
  const allLabel = all.closest('label');
  const count = fieldset.querySelector('[data-selected-count]');
  const empty = fieldset.querySelector('[data-no-match]');
  const rows = [...fieldset.querySelectorAll('[data-project]')];
  const boxes = rows.map((row) => row.querySelector('input[name=namespace]'));
  const sync = () => {
    const checked = boxes.filter((box) => box.checked).length;
    all.checked = checked === boxes.length;
    all.indeterminate = checked > 0 && checked < boxes.length;
    count.textContent = checked + ' of ' + boxes.length + ' selected';
  };
  search.addEventListener('input', () => {
    const terms = search.value.toLowerCase().split(/\s+/).filter(Boolean);
    rows.forEach((row) => {
      const name = row.dataset.project.toLowerCase();
      row.hidden = !terms.every((term) => name.includes(term));
    });
    allLabel.hidden = terms.length > 0;
    empty.hidden = rows.some((row) => !row.hidden);
  });
  all.addEventListener('change', () => {
    for (const box of boxes) box.checked = all.checked;
    sync();
  });
  for (const box of boxes) box.addEventListener('change', sync);
  tools.hidden = false;
  sync();
}
