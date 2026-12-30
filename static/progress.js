(() => {
    // The regular GET form works without JavaScript or streaming support.
    if (!window.fetch || !window.TextDecoderStream || !window.ReadableStream) return;

    const form = document.querySelector('#download-form');
    const button = form.querySelector('button');
    const input = form.querySelector('input');
    const panel = document.querySelector('#job-progress');
    const stage = document.querySelector('#job-stage');
    const estimate = document.querySelector('#job-estimate');
    const bar = panel.querySelector('progress');
    const results = document.querySelector('#download-results');
    const labels = {
        queued: 'Queued',
        downloading: 'Downloading',
        converting: 'Converting',
        completed: 'Download complete',
        failed: 'Download failed'
    };

    function show(event) {
        const done = event.stage === 'completed';
        const failed = event.stage === 'failed';
        panel.hidden = false;
        panel.dataset.stage = event.stage;
        const label = failed ? event.message : labels[event.stage];
        if (stage.textContent !== label) stage.textContent = label;
        bar.hidden = failed;
        if (done) bar.value = 100;
        else if (event.percent != null) bar.value = event.percent;
        else bar.removeAttribute('value');

        const stats = [];
        if (event.percent != null) stats.push(event.percent + '%');
        if (event.eta > 0) {
            const minutes = Math.floor(event.eta / 60);
            const seconds = event.eta % 60;
            stats.push((minutes ? minutes + 'm ' : '') + seconds + 's left');
        }
        estimate.textContent = stats.join(' · ');
        // This is the same escaped Go template as the standard form response.
        if (done) results.innerHTML = event.html;
        return done || failed;
    }

    async function download() {
        const url = new URL(form.action);
        url.search = new URLSearchParams(new FormData(form));
        const response = await fetch(url, { headers: { Accept: 'application/x-ndjson' } });
        if (!response.ok) {
            const message = response.status === 400 ? await response.text() : 'The server could not start the download. Please retry.';
            show({ stage: 'failed', message });
            return;
        }
        const reader = response.body.pipeThrough(new TextDecoderStream()).getReader();
        let pending = '';
        for (;;) {
            const { value, done } = await reader.read();
            if (done) throw new Error('Incomplete response');
            pending += value;
            const lines = pending.split('\n');
            pending = lines.pop();
            for (const line of lines) {
                if (show(JSON.parse(line))) return;
            }
        }
    }

    form.addEventListener('submit', async event => {
        event.preventDefault();
        if (button.disabled) return;
        button.disabled = true;
        input.readOnly = true;
        form.setAttribute('aria-busy', 'true');
        results.querySelector('[role="alert"]')?.remove();
        show({ stage: 'queued' });
        try {
            await download();
        } catch {
            show({ stage: 'failed', message: 'Connection lost. Retry to rejoin the download or open the saved file.' });
        } finally {
            button.disabled = false;
            input.readOnly = false;
            form.removeAttribute('aria-busy');
        }
    });
})();
