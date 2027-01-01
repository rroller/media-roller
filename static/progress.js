(() => {
    const results = document.querySelector('#download-results');
    // A normal image remains visible on mobile until a tap starts playback.
    const posters = window.IntersectionObserver && new IntersectionObserver(entries => {
        for (const entry of entries) {
            if (!entry.isIntersecting) continue;
            posters.unobserve(entry.target);
            entry.target.src = entry.target.dataset.poster;
        }
    }, {rootMargin: '120px'});

    results.addEventListener('click', event => {
        const cover = event.target.closest('.video-cover');
        if (!cover || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        const video = document.createElement('video');
        video.controls = true;
        video.playsInline = true;
        video.src = cover.href;
        video.setAttribute('aria-label', cover.getAttribute('aria-label'));
        cover.replaceWith(video);
        video.play().catch(() => {
            // Keep native controls available if autoplay was blocked.
            if (video.error) {
                video.replaceWith(cover);
                const message = document.createElement('span');
                message.className = 'play-error';
                message.textContent = 'Playback unavailable. Try Convert → iPhone.';
                cover.querySelector('.play-error')?.remove();
                cover.append(message);
            }
        });
    });

    function refreshLibrary() {
        posters?.disconnect();
        for (const image of results.querySelectorAll('img[data-poster]:not([src])')) {
            if (posters) posters.observe(image);
            else image.src = image.dataset.poster;
        }
        if (window.HTMLDialogElement) {
            for (const trigger of results.querySelectorAll('.convert-open')) {
                trigger.hidden = false;
                const actions = trigger.closest('.actions');
                actions.querySelector('.trim-open').hidden = !actions.querySelector('template').content.querySelector('[data-audio="false"]');
            }
        }
        for (const date of results.querySelectorAll('time[datetime]')) {
            date.textContent = new Date(date.dateTime).toLocaleString(undefined, {dateStyle:'medium', timeStyle:'short'});
        }
        const search = results.querySelector('#library-search');
        if (search) search.hidden = false;
    }

    let timer, request;
    function cancelSearch() {
        clearTimeout(timer);
        request?.controller.abort();
        request = null;
    }

    function finishSearch() {
        request = null;
        const status = results.querySelector('#library-status');
        if (status) status.textContent = '';
        results.querySelector('#library-content')?.removeAttribute('aria-busy');
    }

    // Show feedback immediately, including while waiting for typing to pause.
    function browse(url, recent, delay = 0) {
        // Enter can arrive while the search started by typing is already running.
        if (!recent && request?.url === url.href) return;
        cancelSearch();
        const content = results.querySelector('#library-content');
        results.querySelector('#library-error').hidden = true;
        content.setAttribute('aria-busy', 'true');
        const status = results.querySelector('#library-status');
        const message = url.search ? 'Searching…' : 'Loading…';
        if (status.textContent !== message) status.textContent = message;
        if (delay) timer = setTimeout(() => loadLibrary(url, recent, content), delay);
        else loadLibrary(url, recent, content);
    }

    // Keep the form and any active download intact while searching other pages.
    async function loadLibrary(url, recent, content) {
        const controller = new AbortController();
        const {signal} = controller;
        request = {url: url.href, controller};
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
            if (!signal.aborted) results.querySelector('#library-error').hidden = false;
        } finally {
            // An older, cancelled request must not clear the next search's status.
            if (!signal.aborted) finishSearch();
        }
    }

    function searchLibrary(input, immediate = false) {
        const query = input.value.trim();
        if (results.hasAttribute('data-library')) {
            if (!window.fetch || !window.AbortController) return;
            const url = new URL('/', location.href);
            for (const [key, value] of new FormData(input.form)) {
                if (value.trim()) url.searchParams.set(key, value.trim());
            }
            browse(url, null, query && !immediate ? 200 : 0);
            return;
        }
        // Standalone download responses and private libraries stay local.
        for (const card of results.querySelectorAll('.media-card')) {
            card.hidden = !card.textContent.toLowerCase().includes(query.toLowerCase());
        }
        results.querySelector('#no-matches').hidden = !!results.querySelector('.media-card:not([hidden])');
    }

    const searchForm = results.querySelector('#library-search');
    const filters = results.querySelector('#library-filters');
    const picker = results.querySelector('#site-picker');
    const toggle = results.querySelector('#filter-toggle');
    const clear = results.querySelector('#clear-filters');

    function updateFilters() {
        const count = [...filters.querySelectorAll('input, select')].filter(field => field.value).length;
        toggle.querySelector('span').textContent = count || '';
        clear.hidden = count === 0;
        picker.classList.toggle('active', !!searchForm.elements.site.value);
    }

    function resetFilters() {
        if (!filters) return;
        for (const field of filters.querySelectorAll('input, select')) field.value = '';
        picker.querySelector('summary span').textContent = 'All sites';
        picker.open = false;
        updateFilters();
    }

    // Discover every site on demand without slowing down the first page.
    async function loadSites(signal) {
        const options = picker.querySelector('#site-options');
        const loading = document.createElement('span');
        loading.setAttribute('role', 'status');
        loading.textContent = 'Loading sites…';
        function option(host, label) {
            const button = document.createElement('button');
            button.type = 'button';
            button.value = host;
            button.textContent = label;
            button.setAttribute('aria-pressed', String(host === searchForm.elements.site.value));
            options.append(button);
        }
        options.replaceChildren();
        option('', 'All sites');
        options.append(loading);
        try {
            const response = await fetch('/?library=sites', {signal});
            if (!response.ok) throw new Error();
            const sites = await response.json();
            if (signal.aborted) return;
            loading.remove();
            for (const [host, label] of Object.entries(sites).sort((a, b) => a[1].localeCompare(b[1]))) {
                option(host, label);
            }
        } catch {
            if (!signal.aborted) loading.textContent = 'Could not load sites. Reopen to retry.';
        }
    }

    if (filters && window.fetch && window.AbortController) {
        searchForm.elements.site.type = 'hidden';
        searchForm.querySelector('[type=submit]').hidden = true;
        toggle.hidden = picker.hidden = false;
        updateFilters();
        toggle.addEventListener('click', () => {
            picker.open = false;
            toggle.setAttribute('aria-expanded', String(toggle.getAttribute('aria-expanded') !== 'true'));
        });
        clear.addEventListener('click', () => {
            resetFilters();
            searchLibrary(searchForm.elements.q, true);
        });
        filters.addEventListener('change', () => {
            updateFilters();
            searchLibrary(searchForm.elements.q, true);
        });
        let sitesRequest;
        picker.addEventListener('toggle', () => {
            sitesRequest?.abort();
            if (!picker.open) return;
            sitesRequest = new AbortController();
            loadSites(sitesRequest.signal);
        });
        picker.addEventListener('click', event => {
            const button = event.target.closest('button');
            if (!button) return;
            searchForm.elements.site.value = button.value;
            picker.querySelector('summary span').textContent = button.textContent;
            picker.open = false;
            picker.querySelector('summary').focus();
            updateFilters();
            searchLibrary(searchForm.elements.q, true);
        });
        document.addEventListener('click', event => {
            if (!picker.contains(event.target)) picker.open = false;
        });
        picker.addEventListener('keydown', event => {
            if (event.key !== 'Escape') return;
            picker.open = false;
            picker.querySelector('summary').focus();
        });
    }

    function addResult(html) {
        cancelSearch();
        finishSearch();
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
            results.querySelector('.media-library').hidden = false;
            resetFilters();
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
        if (results.hasAttribute('data-library') && (!window.fetch || !window.AbortController)) return;
        event.preventDefault();
        searchLibrary(event.target.elements.q, true);
    });
    refreshLibrary();

    const form = document.querySelector('#download-form');
    const format = form.querySelector('select');
    const clip = form.querySelector('#gif-clip');
    const quality = form.elements.namedItem('quality');
    function updatePreset() {
        quality.closest('label').hidden = ['mp3', 'gif', 'data-saver'].includes(format.value);
        quality.disabled = quality.closest('label').hidden || format.disabled;
        form.querySelector('#preset-hint').textContent = format.selectedOptions[0].dataset.hint || '';
        clip.hidden = format.value !== 'gif';
        for (const field of clip.querySelectorAll('input')) {
            field.disabled = clip.hidden || format.disabled;
        }
    }
    format.addEventListener('change', updatePreset);
    window.addEventListener('pageshow', updatePreset);
    updatePreset();

    const streaming = window.fetch && window.TextDecoderStream && window.ReadableStream;
    const dialog = document.querySelector('#convert-dialog');
    const convert = dialog.querySelector('form');
    const item = convert.elements.namedItem('item');
    const output = convert.elements.preset;
    const status = dialog.querySelector('#convert-status');
    const submit = dialog.querySelector('button[type=submit]');
    const cancel = dialog.querySelector('.convert-actions button[type=button]');
    const timing = convert.querySelector('.clip-fields');
    const [start, end] = timing.querySelectorAll('input');
    const player = convert.querySelector('#trim-player');
    const video = document.createElement('video');
    video.id = 'trim-video';
    video.setAttribute('aria-label', 'Video to trim');
    video.controls = video.playsInline = true;
    video.preload = 'metadata';
    const tools = convert.querySelector('#trim-tools');
    const preview = tools.querySelector('#preview-clip');
    let previewing = false;

    function validateTrim() {
        const invalid = output.value === 'trim' && end.valueAsNumber <= start.valueAsNumber;
        end.setCustomValidity(invalid ? 'End must be after start.' : '');
    }
    timing.addEventListener('input', validateTrim);
    function resetPlayer() {
        previewing = false;
        video.pause();
        video.remove();
        video.removeAttribute('src');
        video.load();
    }
    dialog.addEventListener('close', () => {
        video.pause();
        if (!submit.disabled) resetPlayer();
    });
    video.addEventListener('loadedmetadata', () => {
        if (!Number.isFinite(video.duration) || output.value !== 'trim') return;
        const length = Number(video.duration.toFixed(3));
        start.max = end.max = length;
        if (!end.value) end.value = length;
        for (const button of tools.querySelectorAll('button')) button.disabled = false;
    });
    video.addEventListener('error', () => {
        if (!video.hasAttribute('src')) return;
        player.hidden = tools.hidden = true;
        dialog.querySelector('#convert-hint').textContent = 'Preview unavailable. Enter the start and end in seconds.';
    });
    tools.addEventListener('click', event => {
        const mark = event.target.dataset.mark;
        if (!mark) return;
        const input = mark === 'start' ? start : end;
        input.value = Number(video.currentTime.toFixed(3));
        validateTrim();
    });
    preview.addEventListener('click', () => {
        if (!convert.reportValidity()) return;
        video.currentTime = start.valueAsNumber;
        previewing = true;
        video.play().catch(() => { previewing = false; });
    });
    video.addEventListener('timeupdate', () => {
        if (previewing && video.currentTime >= end.valueAsNumber) video.pause();
    });
    video.addEventListener('pause', () => { previewing = false; });

    function setTiming(trim) {
        resetPlayer();
        player.hidden = tools.hidden = !trim;
        timing.hidden = !trim && output.value !== 'gif';
        start.disabled = end.disabled = timing.hidden;
        start.required = end.required = trim;
        start.step = end.step = trim ? '0.001' : '1';
        start.inputMode = end.inputMode = trim ? 'decimal' : 'numeric';
        start.max = trim ? '' : '86400';
        end.min = trim ? '0.001' : '1';
        end.max = trim ? '' : '15';
        end.name = trim ? 'end' : 'duration';
        end.closest('label').querySelector('span').textContent = trim ? 'End (seconds)' : 'Duration (1–15 s)';
        start.value = 0;
        end.value = trim ? '' : 5;
        validateTrim();
        if (!trim) return;
        for (const button of tools.querySelectorAll('button')) button.disabled = true;
        player.append(video);
        video.src = '/download?' + new URLSearchParams({id: convert.elements.namedItem('id').value, item: item.value, inline: 1});
    }

    function updateConversion() {
        const audio = item.selectedOptions[0].dataset.audio === 'true';
        for (const option of output.options) {
            option.disabled = audio && option.value !== 'mp3';
        }
        if (audio) output.value = 'mp3';
        const trim = output.value === 'trim';
        setTiming(trim);
        dialog.querySelector('h2').textContent = trim ? 'Trim video' : 'Convert a copy';
        submit.textContent = trim ? 'Save clip' : 'Convert';
        dialog.querySelector('#convert-hint').textContent = output.selectedOptions[0].dataset.hint;
        status.dataset.stage = '';
        status.textContent = 'The original stays in your library.';
    }

    results.addEventListener('click', event => {
        const trigger = event.target.closest('.convert-open, .trim-open');
        if (!trigger) return;
        if (submit.disabled) {
            dialog.showModal();
            return;
        }
        const card = trigger.closest('.media-card');
        convert.reset();
        convert.elements.namedItem('id').value = card.dataset.id;
        dialog.querySelector('.convert-title').textContent = card.querySelector('h3').textContent;
        item.replaceChildren(card.querySelector('.convert-items').content.cloneNode(true));
        item.closest('label').hidden = item.options.length < 2;
        if (trigger.matches('.trim-open')) {
            item.value = item.querySelector('[data-audio="false"]').value;
            output.value = 'trim';
        } else {
            output.value = 'ios';
        }
        updateConversion();
        dialog.showModal();
    });
    item.addEventListener('change', updateConversion);
    output.addEventListener('change', updateConversion);
    cancel.addEventListener('click', () => dialog.close());

    function showConversion(event) {
        status.dataset.stage = event.stage;
        if (event.stage === 'failed') {
            status.textContent = event.message;
            if (!dialog.open) dialog.showModal();
            return true;
        }
        if (event.stage === 'completed') {
            const viewing = dialog.open;
            dialog.close();
            addResult(event.html);
            if (viewing) results.querySelector('.media-card').scrollIntoView({block:'nearest'});
            return true;
        }
        status.textContent = event.stage === 'queued' ? 'Queued…' : 'Converting a copy…';
        return false;
    }

    convert.addEventListener('submit', async event => {
        if (!streaming) return;
        event.preventDefault();
        if (submit.disabled) return;
        video.pause();
        const body = new URLSearchParams(new FormData(convert));
        const controls = convert.querySelectorAll('button[type=submit], #trim-tools button:not(:disabled), select, input:not(:disabled)');
        for (const control of controls) control.disabled = true;
        cancel.textContent = 'Run in background';
        showConversion({stage:'queued'});
        try {
            await runJob(convert.action, {method:'POST', body}, showConversion);
        } catch {
            showConversion({stage:'failed', message:'Connection lost. Retry to rejoin the conversion.'});
        } finally {
            cancel.textContent = 'Cancel';
            for (const control of controls) control.disabled = false;
        }
    });

    // Both forms also work with ordinary HTML responses.
    if (!streaming) return;

    const button = form.querySelector('button');
    const input = form.querySelector('input');
    const panel = document.querySelector('#job-progress');
    const stage = document.querySelector('#job-stage');
    const estimate = document.querySelector('#job-estimate');
    const bar = panel.querySelector('progress');
    const background = document.querySelector('#background-job');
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
        if (event.speed) {
            const mib = event.speed / 1048576;
            stats.push(mib >= 1 ? mib.toFixed(1) + ' MiB/s' : Math.ceil(event.speed / 1024) + ' KiB/s');
        }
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

    async function runJob(url, options, report) {
        const response = await fetch(url, {...options, headers: { Accept: 'application/x-ndjson' }});
        if (!response.ok) {
            const message = [400, 404].includes(response.status) ? await response.text() : 'The server could not start the job. Please retry.';
            report({ stage: 'failed', message });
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
                if (report(JSON.parse(line))) return;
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
            const url = new URL(form.action);
            url.search = new URLSearchParams(fields);
            const controller = new AbortController();
            if (background) background.onclick = () => controller.abort();
            await runJob(url, {signal:controller.signal}, event => {
                // Only detach once the server has acknowledged the job.
                const finished = show(event);
                if (background) background.hidden = finished;
                return finished;
            });
        } catch (error) {
            if (error.name === 'AbortError') {
                stage.textContent = 'Running in background';
                estimate.textContent = '';
                bar.hidden = true;
                input.value = '';
            } else {
                show({ stage: 'failed', message: 'Connection lost. Retry to rejoin the download or open the saved file.' });
            }
        } finally {
            if (background) {
                background.hidden = true;
                background.onclick = null;
            }
            button.disabled = false;
            format.disabled = false;
            updatePreset();
            input.readOnly = false;
            form.removeAttribute('aria-busy');
        }
    });
})();
