(() => {
    if (!window.fetch || !window.AbortController) return;
    const input = document.querySelector('#download-form [name=url]');
    const button = document.querySelector('#preview-link');
    const panel = document.querySelector('#link-preview');
    const image = panel.querySelector('img');
    const title = panel.querySelector('strong');
    const status = panel.querySelector('[role=status]');
    const quality = input.form.elements.namedItem('quality');
    const defaults = [2160, 1440, 1080, 720, 480, 360];
    function setQualities(sizes, selected = quality.value) {
        const choices = [...sizes];
        if (selected && !choices.includes(Number(selected))) {
            if (sizes === defaults) choices.push(Number(selected));
            else selected = String(choices.find(q => q <= Number(selected)) || choices.at(-1));
        }
        quality.replaceChildren(new Option('Best', ''));
        for (const size of choices) {
            quality.add(new Option(size === 2160 ? '4K' : size + 'p', String(size)));
        }
        quality.value = selected;
    }
    setQualities(defaults, quality.dataset.initial);
    let request;
    button.hidden = false;

    function reset() {
        request?.abort();
        setQualities(defaults);
        panel.hidden = image.hidden = true;
        image.removeAttribute('src');
        title.textContent = status.textContent = '';
        button.setAttribute('aria-expanded', 'false');
        button.textContent = 'Preview';
    }

    function duration(seconds) {
        const hours = Math.floor(seconds / 3600);
        const minutes = Math.floor(seconds / 60) % 60;
        const pad = n => String(n).padStart(2, '0');
        return (hours ? hours + ':' + pad(minutes) : minutes) + ':' + pad(seconds % 60);
    }

    input.addEventListener('input', reset);
    document.querySelector('#background-job')?.addEventListener('click', reset);
    button.addEventListener('click', async () => {
        if (!panel.hidden) return reset();
        if (!input.reportValidity()) return;
        const url = input.value;
        request = new AbortController();
        const {signal} = request;
        panel.hidden = false;
        button.setAttribute('aria-expanded', 'true');
        button.textContent = 'Cancel preview';
        status.textContent = 'Looking up media…';
        try {
            const response = await fetch('/api/preview', {method:'POST', body:new URLSearchParams({url}), signal});
            if (!response.ok) throw new Error([400,422,503].includes(response.status) ? (await response.text()).trim() : '');
            const info = await response.json();
            if (signal.aborted || input.value !== url) return;
            title.textContent = info.title;
            if (info.qualities?.length) setQualities(info.qualities);
            const parts = [];
            if (info.duration) parts.push(duration(info.duration));
            if (info.width && info.height) parts.push(info.width + ' × ' + info.height);
            if (info.size) parts.push('≈ ' + (info.size / 1048576).toFixed(1) + ' MB source');
            status.textContent = parts.join(' · ');
            if (info.thumbnail) {
                image.src = info.thumbnail;
                image.hidden = false;
                image.onerror = () => { image.hidden = true; };
            }
            button.textContent = 'Hide preview';
        } catch (error) {
            if (signal.aborted) return;
            status.textContent = error.message || 'Preview unavailable. Try downloading directly.';
            button.textContent = 'Close preview';
        }
    });
})();
