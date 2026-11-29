for (const form of document.querySelectorAll('form[data-wiki-language]')) {
  const errors = JSON.parse(form.dataset.errors);
  const input = form.elements.namedItem('wiki_language');
  const notice = form.querySelector('[role="status"]');
  const problem = form.querySelector('[role="alert"]');
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    const button = event.submitter;
    if (button) button.disabled = true;
    notice.textContent = '';
    problem.textContent = '';
    problem.removeAttribute('lang');
    const requested = input.value;
    try {
      const response = await fetch(form.action, {
        method: 'PATCH',
        headers: {'Content-Type': 'application/json'},
        body: JSON.stringify({wiki_language: requested}),
      });
      if (response.status === 204) {
        notice.textContent = form.dataset.noChange;
        return;
      }
      if (!response.ok) {
        const {error} = await response.json();
        const knownError = error && Object.hasOwn(errors, error);
        if (error && !knownError) problem.lang = '';
        problem.textContent = error ? (knownError ? errors[error] : error) : form.dataset.saveFailed;
        return;
      }
      const {wiki_language: tag} = await response.json();
      if (input.value === requested) input.value = tag;
      notice.textContent = form.dataset.saved.replace('{tag}', tag) + '\n' + form.dataset.rewrite;
    } catch {
      problem.textContent = form.dataset.networkError;
    } finally {
      if (button) button.disabled = false;
    }
  });
}
