(() => {
    const page = document.querySelector('#watch-page');
    const source = page.querySelector('#watch-source');
    const placeholder = page.querySelector('#watch-placeholder');
    const share = page.querySelector('#watch-share');
    const address = page.querySelector('#watch-address');
    const feedback = page.querySelector('#watch-feedback');
    let link, fields;
    const title = page.querySelector('#watch-title');
    const stage = page.querySelector('#watch-stage');
    const message = page.querySelector('#watch-message');
    const tools = page.querySelector('#watch-tools');
    const quality = page.querySelector('#watch-quality');
    const speed = page.querySelector('#watch-speed');
    const retry = page.querySelector('#watch-retry');
    const save = page.querySelector('#watch-save');
    let request, session, player, detach;

    function release(id) {
        fetch('/api/watch?id=' + encodeURIComponent(id), {method:'DELETE', keepalive:true}).catch(() => {});
    }

    function unload() {
        detach?.();
        detach = null;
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
        retry.textContent = 'Retry';
        retry.hidden = placeholder.hidden = false;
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
        const selected = quality.selectedOptions[0];
        function fallback() {
            if (video !== player) return;
            // A browser can claim support for a container but reject its codec.
            selected.disabled = true;
            const remaining = [...quality.options].filter(option => !option.disabled);
            const next = remaining.find(option => !session.tracks[option.value].audioCodec) || remaining[0];
            if (!next) return failed();
            feedback.textContent = selected.text + ' unavailable. Trying ' + next.text + '.';
            quality.value = next.value;
            quality.disabled = remaining.length === 1;
            play(video.currentTime || position, video.readyState ? video.paused : paused);
        }
        video.addEventListener('error', fallback);
        const url = '/stream?id=' + encodeURIComponent(session.id) + '&track=' + quality.value;
        const track = session.tracks[quality.value];
        if (track.audioCodec) {
            detach = watchMP4.attach(video, url, track, position, fallback);
        } else {
            video.src = url;
        }
        stage.append(video);
        placeholder.hidden = true;
        tools.hidden = false;
        // When autoplay is blocked, leave the native play button available.
        if (!paused) video.play().catch(() => {});
    }

    async function start() {
        stop();
        title.textContent = 'Stream';
        feedback.textContent = '';
        message.textContent = 'Finding a playable stream…';
        placeholder.hidden = false;
        tools.hidden = retry.hidden = true;
        request = new AbortController();
        const {signal} = request;
        try {
            const body = new URLSearchParams({url:link});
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
            document.title = data.title + ' · Media Roller';
            const probe = document.createElement('video');
            const tracks = data.tracks.map((t, i) => ({...t, i})).filter(t =>
                t.audioCodec ? typeof watchMP4 !== 'undefined' && watchMP4.supported(t) : probe.canPlayType(t.type));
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
            const limit = fields.get('quality');
            if (limit) {
                const known = tracks.filter(t => t.quality);
                const best = known.find(t => t.quality <= Number(limit)) || known.at(-1);
                if (best) quality.value = String(best.i);
            }
            quality.disabled = tracks.length === 1;
            play();
        } catch {
            if (!signal.aborted) failed();
        }
    }

    function loadLink() {
        stop();
        fields = new URLSearchParams(location.hash.slice(1));
        link = fields.get('url');
        feedback.textContent = '';
        address.hidden = tools.hidden = retry.hidden = true;
        placeholder.hidden = false;
        document.title = 'Stream · Media Roller';
        const info = page.querySelector('#watch-info');
        const home = page.querySelector('#watch-home');
        info.hidden = true;
        home.hidden = false;
        let url;
        try {
            url = new URL(link);
        } catch {
            message.textContent = 'Open a video from the home page to start watching.';
            return;
        }
        if (!['https:', 'http:'].includes(url.protocol)) {
            message.textContent = 'Use an HTTP or HTTPS video link.';
            return;
        }
        if (url.username || url.password) {
            message.textContent = 'Use a video link without a username or password.';
            return;
        }
        info.hidden = false;
        home.hidden = true;
        title.textContent = 'Stream';
        source.textContent = url.hostname;
        let localClick = false;
        try {
            localClick = sessionStorage.getItem('watch-click') === location.hash;
            sessionStorage.removeItem('watch-click');
        } catch {}
        if (localClick) return start();
        // Shared links require a tap before making requests to a third party.
        message.textContent = 'Video from ' + url.hostname;
        retry.textContent = 'Play';
        retry.hidden = false;
    }

    retry.addEventListener('click', start);
    window.addEventListener('pagehide', stop);
    window.addEventListener('pageshow', event => {
        if (event.persisted) loadLink();
    });
    window.addEventListener('hashchange', loadLink);
    quality.addEventListener('change', () => {
        feedback.textContent = '';
        play(player.currentTime, player.paused);
    });
    speed.addEventListener('change', () => { player.playbackRate = Number(speed.value); });
    tools.querySelectorAll('[data-skip]').forEach(button => {
        button.addEventListener('click', () => {
            if (!Number.isFinite(player.duration)) return;
            player.currentTime = Math.min(player.duration, Math.max(0, player.currentTime + Number(button.dataset.skip)));
        });
    });
    save.addEventListener('click', () => {
        const params = new URLSearchParams({url:link});
        for (const key of ['preset', 'quality', 'start', 'duration']) {
            if (fields.has(key)) params.set(key, fields.get(key));
        }
        location.assign('/fetch?' + params);
    });

    function showAddress() {
        address.value = location.href;
        address.hidden = false;
        address.focus();
        address.select();
        feedback.textContent = 'Select and copy this link.';
    }
    page.querySelector('#watch-copy').addEventListener('click', async () => {
        try {
            await navigator.clipboard.writeText(location.href);
            feedback.textContent = 'Link copied';
            address.hidden = true;
        } catch {
            showAddress();
        }
    });
    share.hidden = !navigator.share;
    share.addEventListener('click', async () => {
        try {
            await navigator.share({title:document.title, url:location.href});
        } catch (error) {
            if (error.name !== 'AbortError') showAddress();
        }
    });
    loadLink();
})();
