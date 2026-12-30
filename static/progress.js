(() => {
    const results = document.querySelector('#download-results');
    // preload="none" still allows browsers to fetch every video poster.
    const posters = window.IntersectionObserver && new IntersectionObserver(entries => {
        for (const entry of entries) {
            if (!entry.isIntersecting) continue;
            const video = entry.target;
            posters.unobserve(video);
            video.poster = video.dataset.poster;
        }
    }, {rootMargin: '120px'});

    function refreshLibrary() {
        posters?.disconnect();
        for (const video of results.querySelectorAll('video[data-poster]:not([poster])')) {
            if (posters) posters.observe(video);
            else video.poster = video.dataset.poster;
        }
        for (const date of results.querySelectorAll('time[datetime]')) {
            date.textContent = new Date(date.dateTime).toLocaleString(undefined, {dateStyle:'medium', timeStyle:'short'});
        }
        const search = results.querySelector('#library-search');
        if (search) search.hidden = false;
    }

    let timer, request;
    function stopSearch() {
        clearTimeout(timer);
        request?.abort();
        results.querySelector('#library-content')?.removeAttribute('aria-busy');
    }

    // Keep the form and any active download intact while searching other pages.
    async function browse(url, recent) {
        stopSearch();
        const content = results.querySelector('#library-content');
        results.querySelector('#library-error').hidden = true;
        content.setAttribute('aria-busy', 'true');
        request = new AbortController();
        const {signal} = request;
        try {
            const fragment = new URL(url);
            fragment.searchParams.set('library', '1');
            const response = await fetch(fragment, {signal});
            if (!response.ok) throw new Error('Library unavailable');
            const template = document.createElement('template');
            template.innerHTML = await response.text();
            if (signal.aborted) return;
            const next = template.content.querySelector('#library-content');
            if (!next) throw new Error('Library unavailable');
            // A repeated download may already be on an older page.
            if (recent) {
                next.querySelector('[data-id="' + recent.dataset.id + '"]')?.remove();
                next.querySelector('.media-grid').prepend(recent);
            }
            content.replaceWith(next);
            history.replaceState(null, '', url);
            refreshLibrary();
        } catch {
            if (!signal.aborted) {
                content.removeAttribute('aria-busy');
                results.querySelector('#library-error').hidden = false;
            }
        }
    }

    function searchLibrary(input) {
        const query = input.value.trim();
        if (results.hasAttribute('data-library')) {
            if (!window.AbortController) return;
            stopSearch();
            const url = new URL('/', location.href);
            if (query) url.searchParams.set('q', query);
            timer = setTimeout(() => browse(url), 300);
            return;
        }
        // Standalone download responses and private libraries stay local.
        for (const card of results.querySelectorAll('.media-card')) {
            card.hidden = !card.textContent.toLowerCase().includes(query.toLowerCase());
        }
        results.querySelector('#no-matches').hidden = !!results.querySelector('.media-card:not([hidden])');
    }

    function addResult(html) {
        stopSearch();
        const grid = results.querySelector('.media-grid');
        if (!grid) {
            results.innerHTML = html;
        } else {
            const template = document.createElement('template');
            template.innerHTML = html;
            for (const card of template.content.querySelectorAll('.media-card')) {
                grid.querySelector('[data-id="' + card.dataset.id + '"]')?.remove();
                grid.prepend(card);
            }
            results.querySelector('input[type="search"]').value = '';
            results.querySelector('#no-matches').hidden = true;
            for (const card of grid.querySelectorAll('.media-card[hidden]')) card.hidden = false;
            if (results.hasAttribute('data-library') && window.AbortController &&
                (location.search || grid.children.length > Number(results.dataset.library))) {
                browse(new URL('/', location.href), grid.firstElementChild);
            }
        }
        refreshLibrary();
    }
    results.addEventListener('input', event => {
        if (event.target.type === 'search') searchLibrary(event.target);
    });
    results.addEventListener('submit', event => {
        if (event.target.id !== 'library-search') return;
        if (results.hasAttribute('data-library') && !window.AbortController) return;
        event.preventDefault();
        searchLibrary(event.target.elements.q);
    });
    refreshLibrary();

    const form = document.querySelector('#download-form');
    const format = form.querySelector('select');
    const clip = form.querySelector('#gif-clip');
    function updatePreset() {
        form.querySelector('#preset-hint').textContent = format.selectedOptions[0].dataset.hint || '';
        clip.hidden = format.value !== 'gif';
        for (const field of clip.querySelectorAll('input')) {
            field.disabled = clip.hidden || format.disabled;
        }
    }
    format.addEventListener('change', updatePreset);
    window.addEventListener('pageshow', updatePreset);
    updatePreset();

    // The regular GET form works without JavaScript or streaming support.
    if (!window.fetch || !window.TextDecoderStream || !window.ReadableStream) return;

    const button = form.querySelector('button');
    const input = form.querySelector('input');
    const panel = document.querySelector('#job-progress');
    const stage = document.querySelector('#job-stage');
    const estimate = document.querySelector('#job-estimate');
    const bar = panel.querySelector('progress');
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
        if (event.total) stats.push('Image ' + event.item + ' of ' + event.total);
        if (event.percent != null) stats.push(event.percent + '%');
        if (event.eta > 0) {
            const minutes = Math.floor(event.eta / 60);
            const seconds = event.eta % 60;
            stats.push((minutes ? minutes + 'm ' : '') + seconds + 's left');
        }
        estimate.textContent = stats.join(' · ');
        // This is the same escaped Go template as the standard form response.
        if (done) addResult(event.html);
        return done || failed;
    }

    async function download(fields) {
        const url = new URL(form.action);
        url.search = new URLSearchParams(fields);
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
        const fields = new FormData(form);
        format.disabled = true;
        updatePreset();
        button.disabled = true;
        input.readOnly = true;
        form.setAttribute('aria-busy', 'true');
        results.querySelector('[role="alert"]')?.remove();
        show({ stage: 'queued' });
        try {
            await download(fields);
        } catch {
            show({ stage: 'failed', message: 'Connection lost. Retry to rejoin the download or open the saved file.' });
        } finally {
            button.disabled = false;
            format.disabled = false;
            updatePreset();
            input.readOnly = false;
            form.removeAttribute('aria-busy');
        }
    });
})();
