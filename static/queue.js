(() => {
    const jobs = document.querySelector('#jobs');
    const error = document.querySelector('#queue-error');
    let timer, loading, previous;
    async function refresh() {
        clearTimeout(timer);
        if (document.hidden || loading) return;
        loading = true;
        try {
            const response = await fetch('/queue?partial=1');
            if (!response.ok) throw new Error();
            const html = await response.text();
            // Leave keyboard focus and taps intact while a control is in use.
            if (html !== previous && !jobs.querySelector(':active, :focus-visible')) {
                jobs.innerHTML = html;
                previous = html;
            }
            error.hidden = true;
        } catch {
            error.hidden = false;
        } finally {
            loading = false;
            timer = setTimeout(refresh, jobs.querySelector('progress, [data-stage="canceling"]') ? 1500 : 8000);
        }
    }
    document.addEventListener('visibilitychange', refresh);
    window.addEventListener('pageshow', refresh);
})();
