(() => {
    const toggle = document.querySelector('#batch-toggle');
    if (!toggle || !window.fetch) return;
    const form = document.querySelector('#download-form');
    const input = form.elements.url;
    const links = form.elements.urls;
    const submit = form.querySelector('#button-submit');
    const result = document.querySelector('#batch-result');
    const preview = document.querySelector('#preview-link');
    toggle.hidden = false;

    function mode(batch) {
        if (submit.disabled) return;
        if (batch && !links.value) links.value = input.value;
        input.dispatchEvent(new Event('input'));
        input.disabled = input.closest('label').hidden = batch;
        links.disabled = links.hidden = !batch;
        preview.hidden = batch || !window.AbortController;
        toggle.setAttribute('aria-pressed', String(batch));
        toggle.textContent = batch ? 'Single link' : 'Batch';
        submit.querySelector('span').textContent = batch ? 'Queue links' : 'Download';
        result.hidden = true;
        document.querySelector('#job-progress').hidden = true;
        (batch ? links : input).focus();
    }

    toggle.addEventListener('click', () => mode(links.disabled));
    input.addEventListener('paste', event => {
        const text = event.clipboardData?.getData('text/plain').trim();
        if (submit.disabled || !text?.includes('\n') || !text.split('\n').every(line => !line.trim() || /^https?:\/\//i.test(line.trim()))) return;
        event.preventDefault();
        links.value = text;
        mode(true);
    });
    links.addEventListener('input', () => { result.hidden = true; });

    // Capture batch submissions before the single-link progress handler.
    form.addEventListener('submit', async event => {
        if (links.disabled) return;
        event.preventDefault();
        event.stopImmediatePropagation();
        if (submit.disabled) return;
        const body = new URLSearchParams(new FormData(form));
        toggle.disabled = submit.disabled = links.readOnly = true;
        result.hidden = false;
        result.removeAttribute('data-error');
        const message = result.querySelector('span');
        const queue = result.querySelector('a');
        queue.hidden = true;
        message.textContent = 'Adding links…';
        try {
            const response = await fetch('/api/batch', {method:'POST',body});
            if (!response.ok) {
                result.setAttribute('data-error', '');
                message.textContent = response.status === 400 ? await response.text() : 'Could not add these links.';
                return;
            }
            const {accepted} = await response.json();
            links.value = input.value = '';
            message.textContent = accepted + (accepted === 1 ? ' link accepted.' : ' links accepted.');
            queue.hidden = false;
        } catch {
            message.textContent = 'Connection lost. Check the queue before retrying.';
            queue.hidden = false;
        } finally {
            toggle.disabled = submit.disabled = links.readOnly = false;
        }
    }, true);
})();
