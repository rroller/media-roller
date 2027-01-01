(() => {
    const dialog = document.querySelector('#watch-dialog');
    if (!dialog?.showModal || !window.fetch || !window.AbortController) return;
    const form = document.querySelector('#download-form');
    const input = form.elements.url;
    const open = document.querySelector('#watch-link');
    const title = dialog.querySelector('#watch-title');
    const stage = dialog.querySelector('#watch-stage');
    const message = dialog.querySelector('#watch-message');
    const tools = dialog.querySelector('#watch-tools');
    const quality = dialog.querySelector('#watch-quality');
    const speed = dialog.querySelector('#watch-speed');
    const retry = dialog.querySelector('#watch-retry');
    const save = dialog.querySelector('#watch-save');
    let request, session, player;
    open.hidden = false;

    function release(id) {
        fetch('/api/watch?id=' + encodeURIComponent(id), {method:'DELETE', keepalive:true}).catch(() => {});
    }

    function unload() {
        if (!player) return;
        const old = player;
        player = null;
        old.pause();
        old.removeAttribute('src');
        old.load();
        old.remove();
    }

    function stop() {
        request?.abort();
        unload();
        if (session) release(session.id);
        session = null;
    }

    function failed(reason) {
        stop();
        retry.hidden = message.hidden = false;
        tools.hidden = true;
        message.textContent = reason || 'Unable to stream this video. Retry or download a copy.';
    }

    function play(position = 0, paused = false) {
        const muted = player?.muted || false;
        const volume = player?.volume ?? 1;
        unload();
        const video = document.createElement('video');
        player = video;
        video.controls = video.playsInline = true;
        video.muted = muted;
        video.volume = volume;
        video.setAttribute('aria-label', title.textContent);
        video.addEventListener('loadedmetadata', () => {
            if (video !== player) return;
            video.classList.toggle('portrait', video.videoHeight > video.videoWidth);
            if (position) video.currentTime = Math.min(position, video.duration);
            video.playbackRate = Number(speed.value);
        });
        video.addEventListener('error', () => {
            if (video !== player) return;
            // A browser can claim support for a container but reject its codec.
            quality.selectedOptions[0].disabled = true;
            const fallback = [...quality.options].find(option => !option.disabled);
            if (!fallback) return failed();
            quality.value = fallback.value;
            play(video.currentTime || position, paused);
        });
        video.src = '/stream?id=' + encodeURIComponent(session.id) + '&track=' + quality.value;
        stage.append(video);
        message.hidden = true;
        tools.hidden = false;
        // When autoplay is blocked, leave the native play button available.
        if (!paused) video.play().catch(() => {});
    }

    async function start() {
        stop();
        title.textContent = 'Watch';
        message.textContent = 'Finding a playable stream…';
        message.hidden = false;
        tools.hidden = retry.hidden = true;
        save.disabled = form.querySelector('#button-submit').disabled;
        if (!dialog.open) dialog.showModal();
        request = new AbortController();
        const {signal} = request;
        try {
            const body = new URLSearchParams({url:input.value});
            const response = await fetch('/api/watch', {method:'POST', body, signal});
            if (!response.ok) {
                const reason = [400,422,503].includes(response.status) ? await response.text() : '';
                if (!signal.aborted) failed(reason);
                return;
            }
            const data = await response.json();
            if (signal.aborted) return release(data.id);
            session = data;
            title.textContent = data.title;
            const probe = document.createElement('video');
            const tracks = data.tracks.map((t, i) => ({...t, i})).filter(t => probe.canPlayType(t.type));
            if (!tracks.length) return failed('Your browser can’t play these formats. Try downloading a copy.');
            tracks.sort((a, b) => b.quality - a.quality);
            quality.replaceChildren();
            for (const t of tracks) {
                let label = t.quality ? t.quality + 'p' : 'Source';
                if (tracks.some(other => other !== t && other.quality === t.quality)) {
                    label += ' ' + (t.type.startsWith('application/') ? 'HLS' : t.type.split('/')[1].toUpperCase());
                }
                quality.add(new Option(label, String(t.i)));
            }
            const limit = form.elements.quality;
            if (!limit.disabled && limit.value) {
                const known = tracks.filter(t => t.quality);
                const best = known.find(t => t.quality <= Number(limit.value)) || known.at(-1);
                if (best) quality.value = String(best.i);
            }
            quality.hidden = tracks.length === 1;
            play();
        } catch {
            if (!signal.aborted) failed();
        }
    }

    open.addEventListener('click', () => {
        if (!input.disabled && input.reportValidity()) start();
    });
    retry.addEventListener('click', start);
    dialog.querySelector('#watch-close').addEventListener('click', () => dialog.close());
    dialog.addEventListener('close', stop);
    window.addEventListener('pagehide', () => {
        stop();
        dialog.close();
    });
    quality.addEventListener('change', () => play(player.currentTime, player.paused));
    speed.addEventListener('change', () => { player.playbackRate = Number(speed.value); });
    tools.querySelectorAll('[data-skip]').forEach(button => {
        button.addEventListener('click', () => {
            if (!Number.isFinite(player.duration)) return;
            player.currentTime = Math.min(player.duration, Math.max(0, player.currentTime + Number(button.dataset.skip)));
        });
    });
    save.addEventListener('click', () => {
        dialog.close();
        form.requestSubmit();
    });
})();
