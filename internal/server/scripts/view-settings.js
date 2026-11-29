
for (const form of document.querySelectorAll('form[data-view-action]')) {
  const errors = JSON.parse(form.dataset.errors);
  const method = form.dataset.viewAction;
  const version = form.dataset.settingsVersion;
  const initial = version ? new FormData(form) : null;
  for (const button of form.querySelectorAll('[data-preset-title]')) {
    button.addEventListener('click', () => {
      form.elements.namedItem('title').value = button.dataset.presetTitle;
      form.elements.namedItem('prompt').value = button.dataset.presetPrompt;
    });
  }
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    const status = form.querySelector('[role="alert"]');
    const button = event.submitter;
    if (button) button.disabled = true;
    status.textContent = '';
    status.removeAttribute('lang');
    try {
      const options = {method};
      if (method !== 'DELETE') {
        options.headers = {'Content-Type': 'application/json'};
        const fields = new FormData(form);
        if (initial) {
          for (const [name, value] of initial) {
            if (fields.get(name) === value) fields.delete(name);
          }
          if (fields.keys().next().done) {
            status.textContent = form.dataset.noChange;
            return;
          }
          options.headers['Kioku-View-Settings-Version'] = version;
        }
        options.body = JSON.stringify(Object.fromEntries(fields));
      }
      const response = await fetch(form.action, options);
      if (!response.ok) {
        const error = await response.json();
        const detail = error.error;
        const knownError = detail && Object.hasOwn(errors, detail);
        if (detail && !knownError) status.lang = '';
        status.textContent = detail ? (knownError ? errors[detail] : detail) : form.dataset.saveFailed;
        if (version && response.status === 409) form.querySelector('[data-view-conflict]').hidden = false;
        return;
      }
      window.location.assign(form.dataset.success || window.location.pathname);
    } catch {
      status.textContent = form.dataset.actionFailed;
    } finally {
      if (button) button.disabled = false;
    }
  });
}
