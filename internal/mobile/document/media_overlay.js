// Runs only inside the existing opaque document. No host bridge or network.
(() => {
  const labels = document.currentScript.dataset;
  let opened = false;
  document.addEventListener('click', event => {
    const media = event.target;
    if (opened || event.defaultPrevented || !(media instanceof HTMLImageElement || media instanceof HTMLVideoElement) ||
        media.closest('a,button,[role="button"],label,[contenteditable],summary,[onclick]')) return;
    const video = media instanceof HTMLVideoElement;
    const source = media.currentSrc || media.src;
    if (!/^(data:(image|video)\/|blob:)/i.test(source)) return;
    // Do not intercept the native video control strip or custom players.
    if (video && (media.controls && (event.clientY > media.getBoundingClientRect().bottom - 48 || !media.paused))) return;
    if (!video && !media.naturalWidth) return;
    if (!window.HTMLDialogElement) return;
    const host = document.createElement('div');
    const shadow = host.attachShadow({mode: 'closed'});
    const dialog = document.createElement('dialog');
    const style = document.createElement('style');
    style.textContent = `dialog {position:fixed;inset:0;width:100%;height:100%;max-width:none;max-height:none;margin:0;padding:0;border:0;background:#101115;color:white;overflow:hidden}
      dialog[open]{display:flex;flex-direction:column} dialog::backdrop{background:#101115}
      main{position:relative;flex:1;overflow:hidden;min-height:0;touch-action:none}
      img,video{position:absolute;left:50%;top:50%;object-fit:contain;user-select:none;-webkit-user-drag:none}
      nav{display:flex;align-items:center;justify-content:center;gap:4px;padding:4px}
      button{font:20px system-ui;background:#ffffff18;color:white;border:none;min-width:44px;height:44px;border-radius:22px}
      output{font:14px system-ui;min-width:52px;text-align:center}`;
    const stage = document.createElement('main');
    const bar = document.createElement('nav');
    const copy = document.createElement(video ? 'video' : 'img');
    copy.src = source;
    if (video) {
      media.pause();
      copy.controls = copy.playsInline = true;
      copy.currentTime = media.currentTime;
    } else { copy.alt = media.alt; }
    const percent = document.createElement('output');
    let zoom = 1, angle = 0, x = 0, y = 0;
    const draw = () => {
      const w = stage.clientWidth, h = stage.clientHeight;
      const swap = angle % 180;
      const ratio = video ? copy.videoWidth / copy.videoHeight : media.naturalWidth / media.naturalHeight;
      const aspect = swap ? 1 / ratio : ratio;
      const dx = Math.max(0, (Math.min(w, h * (aspect || 1)) * zoom - w) / 2);
      const dy = Math.max(0, (Math.min(h, w / (aspect || 1)) * zoom - h) / 2);
      x = Math.max(-dx, Math.min(dx, x)); y = Math.max(-dy, Math.min(dy, y));
      copy.style.width = (swap ? h : w) + 'px'; copy.style.height = (swap ? w : h) + 'px';
      copy.style.transform = `translate(-50%,-50%) translate(${x}px,${y}px) rotate(${angle}deg) scale(${zoom})`;
      percent.textContent = Math.round(100 * zoom) + '%';
    };
    function control(title, text, action) {
      const button = document.createElement('button');
      button.setAttribute('aria-label', title); button.textContent = text;
      button.onclick = () => { action(); if (dialog.open) draw(); };
      bar.append(button);
    }
    control(labels.less, '−', () => zoom = Math.max(.5, zoom / 1.5));
    bar.append(percent);
    control(labels.more, '+', () => zoom = Math.min(6, zoom * 1.5));
    control(labels.rotate, '↻', () => { angle = (angle + 90) % 360; x = y = 0; });
    control(labels.reset, '⛶', () => { zoom = 1; angle = x = y = 0; });
    control(labels.close, '×', () => dialog.close());
    if (!video) {
      stage.ondblclick = () => { zoom = zoom > 1 ? 1 : 2; draw(); };
      // Touch WebViews can report zero or device-pixel movementX/Y. Use
      // successive viewport coordinates in the same CSS units as the image.
      let drag;
      stage.onpointerdown = e => {
        if (!e.isPrimary || e.button !== 0) return;
        stage.setPointerCapture(e.pointerId);
        drag = {id: e.pointerId, x: e.clientX, y: e.clientY};
      };
      stage.onpointermove = e => {
        if (!drag || drag.id !== e.pointerId) return;
        x += e.clientX - drag.x; y += e.clientY - drag.y;
        drag.x = e.clientX; drag.y = e.clientY;
        draw();
      };
      stage.onlostpointercapture = stage.onpointerup = stage.onpointercancel = e => {
        if (drag && drag.id === e.pointerId) drag = null;
      };
    }
    dialog.onclose = () => {
      if (video) { copy.pause(); if (copy.readyState) media.currentTime = copy.currentTime; }
      window.removeEventListener('resize', draw); host.remove(); opened = false;
    };
    stage.append(copy); dialog.append(stage, bar); shadow.append(style, dialog);
    document.body.append(host); dialog.showModal(); opened = true;
    window.addEventListener('resize', draw); draw();
  });
})();
