/* Raut — собственная панель заголовка нативного окна.
   Показывается только в окне приложения (window.__RAUT_NATIVE__ выставляет
   Go-код до загрузки страницы). В обычном браузере панель скрыта. */
'use strict';

(function () {
  if (!window.__RAUT_NATIVE__) return;

  function setup() {
    const bar = document.getElementById('titlebar');
    if (!bar) return;
    document.body.classList.add('native');
    bar.classList.remove('hidden');

    const bMin = document.getElementById('tb-min');
    const bMax = document.getElementById('tb-max');
    const bClose = document.getElementById('tb-close');
    bMin.innerHTML = icon('win-min', 15);
    bClose.innerHTML = icon('x', 15);

    const paintMax = (maxed) => {
      bMax.innerHTML = icon(maxed ? 'restore' : 'win-max', 14);
      bMax.title = maxed ? 'Выйти из полноэкранного режима' : 'Развернуть на весь экран';
    };
    paintMax(false);
    const refreshMax = () => {
      try {
        const p = window.rautWinIsMaximized();
        if (p && p.then) p.then(paintMax).catch(() => {});
      } catch (e) {}
    };
    refreshMax();
    window.addEventListener('resize', refreshMax);

    bMin.onclick = () => { try { window.rautWinMinimize(); } catch (e) {} };
    bMax.onclick = () => {
      try {
        const p = window.rautWinMaximize();
        if (p && p.then) p.then(paintMax).catch(() => {});
        setTimeout(refreshMax, 250);
      } catch (e) {}
    };
    bClose.onclick = () => { try { window.rautWinClose(); } catch (e) {} };

    // Перетаскивание окна за свободную часть панели; двойной клик — разворот.
    const drag = document.getElementById('tb-drag');
    drag.addEventListener('mousedown', (e) => {
      if (e.button !== 0) return;
      if (e.detail === 2) { bMax.onclick(); return; }
      try { window.rautWinDrag(); } catch (err) {}
    });
  }

  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', setup);
  else setup();
})();
