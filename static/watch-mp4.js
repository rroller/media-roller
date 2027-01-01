// Play two indexed fragmented MP4 tracks on one native media timeline.
// The browser only sees same-origin relay paths and requests a short window.
const watchMP4 = (() => {
    const Media = window.MediaSource || window.ManagedMediaSource;
    const mime = (kind, codec) => kind + '/mp4; codecs="' + codec + '"';

    function supported(track) {
        return Media?.isTypeSupported(mime('video', track.videoCodec)) &&
            Media.isTypeSupported(mime('audio', track.audioCodec));
    }

    async function range(url, start, end, signal) {
        const response = await fetch(url, {headers:{Range:'bytes=' + start + '-' + end}, signal});
        const match = /^bytes (\d+)-(\d+)\/(\d+)$/.exec(response.headers.get('Content-Range'));
        if (response.status !== 206 || !match || Number(match[1]) !== start ||
            Number(match[2]) !== Math.min(end, Number(match[3]) - 1) ||
            Number(response.headers.get('Content-Length')) !== Number(match[2]) - start + 1) {
            throw new Error('Invalid MP4 range');
        }
        const data = await response.arrayBuffer();
        if (data.byteLength !== Number(match[2]) - start + 1) throw new Error('Incomplete MP4 range');
        return data;
    }

    // Read the top-level ISO BMFF segment index. Only flat, self-contained
    // byte ranges are supported. Malformed or nested indexes fall back.
    async function index(url, signal) {
        let data = await range(url, 0, 65535, signal);
        let view = new DataView(data);
        for (let offset = 0; offset + 8 <= data.byteLength;) {
            const size = view.getUint32(offset);
            const end = offset + size;
            if (size < 8 || end > 1048576) break;
            if (view.getUint32(offset + 4) !== 0x73696478) { // sidx
                offset = end;
                continue;
            }
            if (end > data.byteLength) {
                data = await range(url, 0, end - 1, signal);
                view = new DataView(data);
            }
            const version = view.getUint8(offset + 8);
            const scale = view.getUint32(offset + 16);
            if (version > 1 || !scale) break;
            const number = at => version ? Number(view.getBigUint64(at)) : view.getUint32(at);
            let ticks = number(offset + 20);
            let byte = end + number(offset + (version ? 28 : 24));
            let cursor = offset + (version ? 40 : 32);
            const count = view.getUint16(cursor - 2);
            if (!count || cursor + count * 12 !== end) break;
            const segments = [];
            for (let i = 0; i < count; i++, cursor += 12) {
                const length = view.getUint32(cursor);
                const duration = view.getUint32(cursor + 4);
                if (!length || length > 64 * 1024 * 1024 || !duration ||
                    !Number.isSafeInteger(byte + length) || !Number.isSafeInteger(ticks + duration)) {
                    throw new Error('Invalid MP4 segment');
                }
                segments.push({byte, length, start:ticks / scale, end:(ticks + duration) / scale});
                ticks += duration;
                byte += length;
            }
            return {url, init:data.slice(0, offset), segments, duration:ticks / scale};
        }
        throw new Error('No MP4 segment index');
    }

    function update(buffer, change) {
        return new Promise((resolve, reject) => {
            buffer.addEventListener('updateend', resolve, {once:true});
            buffer.addEventListener('error', reject, {once:true});
            buffer.addEventListener('updateend', () => buffer.removeEventListener('error', reject), {once:true});
            change();
        });
    }

    function attach(video, url, track, position, fallback) {
        const source = new Media();
        const objectURL = URL.createObjectURL(source);
        const controller = new AbortController();
        const {signal} = controller;
        const fail = () => { if (!signal.aborted) fallback(); };
        video.disableRemotePlayback = true;
        source.addEventListener('sourceopen', () => prepare().catch(fail), {once:true, signal});
        video.src = objectURL;

        async function prepare() {
            const tracks = await Promise.all([index(url, signal), index(url + '&audio=1', signal)]);
            if (signal.aborted) return;
            tracks[0].buffer = source.addSourceBuffer(mime('video', track.videoCodec));
            tracks[1].buffer = source.addSourceBuffer(mime('audio', track.audioCodec));
            source.duration = Math.max(...tracks.map(t => t.duration));
            await Promise.all(tracks.map(t => update(t.buffer, () => t.buffer.appendBuffer(t.init))));
            // Serialize buffer changes. A seek can arrive while an earlier
            // range is in flight, even when playback is paused.
            let busy = false;
            let pending = false;
            async function fill() {
                if (signal.aborted) return;
                if (busy) {
                    pending = true;
                    return;
                }
                busy = true;
                do {
                    pending = false;
                    const results = await Promise.all(tracks.map(fillTrack));
                    if (!pending && results.every(Boolean) && source.readyState === 'open') source.endOfStream();
                } while (pending && !signal.aborted);
                busy = false;
            }
            const pump = () => fill().catch(fail);
            for (const event of ['timeupdate', 'seeking', 'waiting', 'playing']) {
                video.addEventListener(event, pump, {signal});
            }
            source.addEventListener('startstreaming', pump, {signal});
            pump();
        }

        async function fillTrack({buffer, segments, url}) {
            const time = video.readyState ? video.currentTime : position;
            const ranges = buffer.buffered;
            // Drop previous seek windows and old media on long videos.
            if (ranges.length && ranges.start(0) < time - 40) {
                await update(buffer, () => buffer.remove(0, time - 20));
            }
            if (ranges.length && ranges.end(ranges.length - 1) > time + 60) {
                await update(buffer, () => buffer.remove(time + 40, Infinity));
            }
            for (const part of segments) {
                if (part.end <= time) continue;
                if (part.start > time + 18) return false;
                const mid = (part.start + part.end) / 2;
                let buffered = false;
                const current = buffer.buffered;
                for (let i = 0; i < current.length; i++) {
                    if (current.start(i) <= mid && mid < current.end(i)) buffered = true;
                }
                if (buffered) continue;
                // Bound individual requests even for high bitrate sources.
                const end = part.byte + part.length;
                for (let offset = part.byte; offset < end; offset += 4194304) {
                    const bytes = await range(url, offset, Math.min(end, offset + 4194304) - 1, signal);
                    if (signal.aborted) return false;
                    await update(buffer, () => buffer.appendBuffer(bytes));
                }
                if (Math.abs(video.currentTime - time) > 5) return false;
            }
            return true;
        }

        return () => {
            controller.abort();
            URL.revokeObjectURL(objectURL);
        };
    }

    return {supported, attach};
})();
