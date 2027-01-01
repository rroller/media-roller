(() => {
    const form = document.querySelector('#download-form');
    const watch = document.querySelector('#watch-link');
    if (!watch || !window.fetch || !window.AbortController) return;
    watch.hidden = false;
    watch.addEventListener('click', () => {
        const input = form.elements.url;
        if (input.disabled || !input.reportValidity()) return;
        const fields = new URLSearchParams({url:input.value});
        const quality = form.elements.quality;
        if (!quality.disabled && quality.value) fields.set('quality', quality.value);
        const preset = form.elements.preset.value;
        if (preset) fields.set('preset', preset);
        if (preset === 'gif') {
            fields.set('start', form.elements.start.value);
            fields.set('duration', form.elements.duration.value);
        }
        const hash = '#' + fields;
        // Only a deliberate local Watch click should initiate lookup on arrival.
        try { sessionStorage.setItem('watch-click', hash); } catch {}
        location.assign('/watch' + hash);
    });
})();
