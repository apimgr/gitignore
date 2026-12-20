// GitIgnore frontend behaviors. CSS does all theming via custom properties;
// JS only sets the theme cookie, swaps the <html> class, and registers the
// service worker. Kept minimal and CSP-safe (no inline handlers).

var bootRecoveryTimer = window.setTimeout(function () {
  var labels = document.body.dataset;
  function showRecoveryError() {
    var main = document.createElement('main');
    main.className = 'error-page';
    var heading = document.createElement('h1');
    heading.textContent = labels.recoveryTitle;
    var message = document.createElement('p');
    message.textContent = labels.recoveryMessage;
    main.append(heading, message);
    document.body.replaceChildren(main);
  }

  try {
    if (window.sessionStorage.getItem('gitignore_recovered')) {
      showRecoveryError();
      return;
    }
    window.sessionStorage.setItem('gitignore_recovered', '1');
  } catch (_) {
    showRecoveryError();
    return;
  }

  var recoveryTasks = [];
  if ('serviceWorker' in navigator) {
    recoveryTasks.push(navigator.serviceWorker.getRegistrations().then(function (registrations) {
      var rootScope = new URL('/', window.location.href).href;
      return Promise.all(registrations.filter(function (registration) { return registration.scope === rootScope; }).map(function (registration) { return registration.unregister(); }));
    }));
  }
  if ('caches' in window) {
    recoveryTasks.push(caches.keys().then(function (keys) {
      return Promise.all(keys.filter(function (key) { return key.startsWith('gitignore-'); }).map(function (key) { return caches.delete(key); }));
    }));
  }
  Promise.all(recoveryTasks).catch(function () {}).then(function () { window.location.reload(); });
}, 10000);

function completeBootRender() {
  window.clearTimeout(bootRecoveryTimer);
}

document.querySelectorAll('[data-js-indeterminate]').forEach(function (input) {
  input.indeterminate = true;
});

document.querySelectorAll('[data-js-dialog-open]').forEach(function (button) {
  button.addEventListener('click', function () {
    var dialog = document.getElementById(button.dataset.jsDialogOpen);
    if (dialog && typeof dialog.showModal === 'function') dialog.showModal();
  });
});

document.querySelectorAll('dialog.modal [data-js-dialog-close]').forEach(function (button) {
  button.addEventListener('click', function () {
    var dialog = button.closest('dialog');
    if (dialog && dialog.open) dialog.close();
  });
});

document.querySelectorAll('dialog.modal').forEach(function (dialog) {
  dialog.addEventListener('click', function (event) {
    if (event.target === dialog) dialog.close();
  });
});

if (document.readyState === 'loading') {
  document.addEventListener('DOMContentLoaded', completeBootRender, { once: true });
} else {
  completeBootRender();
}

// ============================================================================
// Theme toggle
// ============================================================================
// Preview the next theme while the server-backed form submission completes.
var themeCycle = ['dark', 'light', 'auto'];
document.querySelectorAll('.theme-toggle-form').forEach(function (form) {
  form.addEventListener('submit', function () {
    var html = document.documentElement;
    var current = html.classList.contains('theme-dark') ? 'dark' : html.classList.contains('theme-light') ? 'light' : 'auto';
    var next = themeCycle[(themeCycle.indexOf(current) + 1) % themeCycle.length];
    html.classList.remove('theme-dark', 'theme-light', 'theme-auto');
    html.classList.add('theme-' + next);
  });
});

// The checkbox and labels provide the complete no-JavaScript menu. This
// enhancement adds keyboard operation, focus containment, and desktop overflow
// detection without making the menu depend on JavaScript.
var navCheckbox = document.querySelector('.nav-checkbox');
var navPanel = document.querySelector('.nav-panel');
var navToggle = document.querySelector('.nav-toggle');
var navClose = document.querySelector('[data-js-nav-close]');
var navLinks = document.querySelector('.nav-links');

if (navCheckbox && navPanel && navToggle && navClose) {
  function menuFocusableElements() {
    return Array.prototype.filter.call(navPanel.querySelectorAll(
      'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [role="button"][tabindex], [tabindex]:not([tabindex="-1"])'
    ), function (element) {
      return element.getClientRects().length > 0;
    });
  }

  function syncNavigationState() {
    var isOpen = navCheckbox.checked;
    navPanel.inert = !isOpen;
    navToggle.setAttribute('aria-expanded', String(isOpen));
    if (isOpen) {
      var first = menuFocusableElements()[0];
      if (first) first.focus();
    } else if (navPanel.contains(document.activeElement)) {
      navToggle.focus();
    }
  }

  function toggleNavigationFromKeyboard(event, shouldOpen) {
    if (event.key !== 'Enter' && event.key !== ' ') return;
    event.preventDefault();
    navCheckbox.checked = shouldOpen;
    navCheckbox.dispatchEvent(new Event('change', { bubbles: true }));
  }

  navPanel.inert = !navCheckbox.checked;
  navToggle.setAttribute('aria-expanded', String(navCheckbox.checked));
  navCheckbox.addEventListener('change', syncNavigationState);
  navToggle.addEventListener('keydown', function (event) {
    toggleNavigationFromKeyboard(event, !navCheckbox.checked);
  });
  navClose.addEventListener('keydown', function (event) {
    toggleNavigationFromKeyboard(event, false);
  });
  document.addEventListener('keydown', function (event) {
    if (!navCheckbox.checked) return;
    if (event.key === 'Escape') {
      event.preventDefault();
      navCheckbox.checked = false;
      navCheckbox.dispatchEvent(new Event('change', { bubbles: true }));
      return;
    }
    if (event.key !== 'Tab') return;
    var focusable = menuFocusableElements();
    if (focusable.length === 0) {
      event.preventDefault();
      navToggle.focus();
      return;
    }
    var first = focusable[0];
    var last = focusable[focusable.length - 1];
    if (event.shiftKey && document.activeElement === first) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  });

  function updateNavigationLayout() {
    if (!navLinks) return;
    var desktop = window.matchMedia('(min-width: 768px)').matches;
    document.documentElement.classList.remove('nav-collapsed');
    if (desktop && navLinks.scrollWidth > navLinks.clientWidth + 1) {
      document.documentElement.classList.add('nav-collapsed');
    }
  }

  updateNavigationLayout();
  window.addEventListener('resize', updateNavigationLayout, { passive: true });
  if (document.fonts && document.fonts.ready) {
    document.fonts.ready.then(updateNavigationLayout);
  }
}

document.querySelectorAll('.site-banner-dismiss').forEach(function (form) {
  form.addEventListener('submit', function (event) {
    if (!window.fetch || !window.URLSearchParams) return;
    event.preventDefault();
    fetch(form.action, {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'X-Requested-With': 'fetch' },
      body: new URLSearchParams(new FormData(form)).toString()
    }).then(function (response) {
      if (response.ok) {
        var banner = form.closest('.site-banner');
        if (banner) banner.remove();
      } else {
        form.submit();
      }
    }).catch(function () { form.submit(); });
  });
});

// Clipboard is an optional enhancement; the export text remains selectable
// when clipboard access is unavailable or JavaScript is disabled.
document.querySelectorAll('[data-copy]').forEach(function (btn) {
  btn.addEventListener('click', function () {
    var target = document.getElementById(btn.dataset.copy);
    if (!target) return;
    var text = target.textContent || '';
    if (navigator.clipboard && navigator.clipboard.writeText) {
      navigator.clipboard.writeText(text).then(function () {
        btn.textContent = btn.dataset.copiedLabel || btn.textContent;
      }).catch(function () {});
    }
  });
});

// Toast notifications are visitor-facing action feedback; server-side form
// messages remain visible when JavaScript is unavailable.
var TOAST_DURATIONS = { success: 3000, info: 3000, warning: 5000, error: 0 };
var toastQueue = [];
var activeToasts = [];
var toastSequence = 0;

function dismissToast(id) {
  var index = activeToasts.findIndex(function (entry) { return entry.id === id; });
  if (index < 0) return;
  var entry = activeToasts[index];
  activeToasts.splice(index, 1);
  window.clearTimeout(entry.timer);
  entry.node.classList.remove('toast-visible');
  entry.node.addEventListener('transitionend', function () { entry.node.remove(); }, { once: true });
  window.setTimeout(function () { entry.node.remove(); }, 250);
  renderQueuedToasts();
}

function renderToast(message, type, duration) {
  var container = document.querySelector('.toast-container');
  if (!container) return null;
  var id = ++toastSequence;
  var toast = document.createElement('div');
  toast.className = 'toast toast-' + type;
  toast.setAttribute('role', type === 'error' ? 'alert' : 'status');
  toast.setAttribute('aria-live', type === 'error' ? 'assertive' : 'polite');
  toast.dataset.toastId = String(id);

  var icon = document.createElement('span');
  icon.className = 'toast-icon';
  icon.setAttribute('aria-hidden', 'true');
  icon.textContent = { success: '✓', error: '✗', warning: '⚠', info: 'ℹ' }[type];
  var text = document.createElement('span');
  text.className = 'toast-message';
  text.textContent = message;
  var close = document.createElement('button');
  close.className = 'toast-close';
  close.type = 'button';
  close.setAttribute('aria-label', document.body.dataset.toastDismiss || 'Dismiss');
  close.textContent = '×';
  var progress = document.createElement('span');
  progress.className = 'toast-progress';
  progress.setAttribute('aria-hidden', 'true');
  toast.append(icon, text, close, progress);
  container.prepend(toast);

  var entry = { id: id, node: toast, timer: null, remaining: duration, started: 0 };
  activeToasts.unshift(entry);
  function startTimer() {
    if (entry.remaining <= 0 || entry.timer) return;
    entry.started = Date.now();
    entry.timer = window.setTimeout(function () { dismissToast(id); }, entry.remaining);
  }
  function pauseTimer() {
    if (!entry.timer) return;
    window.clearTimeout(entry.timer);
    entry.timer = null;
    entry.remaining = Math.max(0, entry.remaining - (Date.now() - entry.started));
  }
  close.addEventListener('click', function (event) { event.stopPropagation(); dismissToast(id); });
  toast.addEventListener('click', function () { dismissToast(id); });
  toast.addEventListener('mouseenter', pauseTimer);
  toast.addEventListener('mouseleave', startTimer);
  requestAnimationFrame(function () { toast.classList.add('toast-visible'); });
  startTimer();
  return id;
}

function renderQueuedToasts() {
  while (activeToasts.length < 5 && toastQueue.length) {
    var next = toastQueue.shift();
    renderToast(next.message, next.type, next.duration);
  }
}

function showToast(message, type) {
  type = Object.prototype.hasOwnProperty.call(TOAST_DURATIONS, type) ? type : 'info';
  var bodyData = document.body.dataset;
  var configuredDuration = Number(bodyData.toastDuration);
  var configuredWarningDuration = Number(bodyData.toastWarningDuration);
  if (!Number.isFinite(configuredDuration) || configuredDuration < 0) configuredDuration = 3;
  if (!Number.isFinite(configuredWarningDuration) || configuredWarningDuration < 0) configuredWarningDuration = 5;
  var duration = type === 'warning'
    ? configuredWarningDuration * 1000
    : type === 'error' ? 0 : configuredDuration * 1000;
  if (activeToasts.length >= 5) {
    toastQueue.push({ message: String(message), type: type, duration: duration });
    return null;
  }
  return renderToast(String(message), type, duration);
}

document.addEventListener('keydown', function (event) {
  if (event.key === 'Escape' && activeToasts.length) dismissToast(activeToasts[0].id);
});
window.showToast = showToast;
window.dismissToast = dismissToast;

var flashMessage = document.querySelector('[data-js-flash]');
if (flashMessage) {
  showToast(flashMessage.textContent || '', flashMessage.dataset.type || 'success');
  flashMessage.remove();
}

// ============================================================================
// Service worker registration (PWA offline support)
// ============================================================================
function isInstalledApp() {
  return window.matchMedia('(display-mode: standalone)').matches || window.navigator.standalone === true;
}

function ownServiceWorkerCaches() {
  return caches.keys().then(function (keys) {
    return Promise.all(keys.filter(function (key) { return key.startsWith('gitignore-'); }).map(function (key) { return caches.delete(key); }));
  });
}

function removeServiceWorkers() {
  var rootScope = new URL('/', window.location.href).href;
  return navigator.serviceWorker.getRegistrations().then(function (registrations) {
    return Promise.all(registrations.filter(function (registration) { return registration.scope === rootScope; }).map(function (registration) { return registration.unregister(); }));
  }).then(ownServiceWorkerCaches).catch(function () {});
}

function storeOfflineStrings() {
  if (!('caches' in window)) return;
  var data = document.body.dataset;
  var strings = {
    lang: document.documentElement.lang || 'en', dir: document.documentElement.dir || 'ltr',
    title: data.offlineTitle, heading: data.offlineHeading, message: data.offlineMessage,
    unavailable_title: data.offlineUnavailableTitle, unavailable_heading: data.offlineUnavailableHeading,
    unavailable_message: data.offlineUnavailableMessage, reload: data.offlineReload
  };
  caches.open('gitignore-offline-strings').then(function (cache) {
    return cache.put('/offline-strings.json', new Response(JSON.stringify(strings), { headers: { 'Content-Type': 'application/json' } }));
  }).catch(function () {});
}

var updateAccepted = false;
var updateReloaded = false;
var dirtyForms = new WeakSet();
function reloadAfterUpdate() {
  if (updateReloaded) return;
  updateReloaded = true;
  window.location.reload();
}

function requestUpdateReload() {
  if (currentPageIsDirty()) return false;
  reloadAfterUpdate();
  return true;
}

document.querySelectorAll('form').forEach(function (form) {
  form.addEventListener('input', function () { dirtyForms.add(form); });
  form.addEventListener('change', function () { dirtyForms.add(form); });
  form.addEventListener('submit', function () { dirtyForms.delete(form); });
});

function currentPageIsDirty() {
  var dirty = false;
  document.querySelectorAll('form').forEach(function (form) { if (dirtyForms.has(form)) dirty = true; });
  return dirty;
}

function showUpdatePrompt(registration) {
  if (!isInstalledApp()) {
    if (registration && registration.waiting) registration.waiting.postMessage({ type: 'SKIP_WAITING' });
    return;
  }
  var dock = document.getElementById('banner-dock');
  if (!dock || dock.querySelector('[data-js-update]')) return;
  var banner = document.createElement('aside');
  banner.className = 'site-banner site-banner-info';
  banner.setAttribute('data-js-update', '');
  banner.setAttribute('role', 'status');
  var message = document.createElement('span');
  message.textContent = dock.dataset.updateAvailable || '';
  var apply = document.createElement('button');
  apply.type = 'button';
  apply.className = 'btn btn-primary';
  apply.textContent = dock.dataset.updateNow || '';
  apply.addEventListener('click', function () {
    if (currentPageIsDirty()) {
      message.textContent = dock.dataset.updateReload || message.textContent;
      return;
    }
    acceptAndActivateUpdate();
  });
  var later = document.createElement('button');
  later.type = 'button';
  later.className = 'btn';
  later.textContent = dock.dataset.updateLater || '';
  later.addEventListener('click', function () { banner.remove(); });
  banner.append(message, apply, later);
  dock.appendChild(banner);
}

function acceptAndActivateUpdate() {
  updateAccepted = true;
  navigator.serviceWorker.ready.then(function (registration) {
    if (registration.waiting) {
      registration.waiting.postMessage({ type: 'SKIP_WAITING' });
      window.setTimeout(reloadAfterUpdate, 5000);
    } else {
      reloadAfterUpdate();
    }
  }).catch(reloadAfterUpdate);
}

if ('serviceWorker' in navigator) {
  navigator.serviceWorker.addEventListener('controllerchange', function () {
    if (updateAccepted) reloadAfterUpdate();
  });

  window.addEventListener('load', function () {
    storeOfflineStrings();
    var variantMeta = document.querySelector('meta[name="offline-variant"]');
    var workerRequired = document.querySelector('meta[name="service-worker"][content="required"]') !== null;
    if (!isInstalledApp() && !workerRequired) {
      removeServiceWorkers();
      return;
    }
    navigator.serviceWorker.register('/sw.js', { scope: '/', updateViaCache: 'none' }).then(function (registration) {
      if (registration.waiting && navigator.serviceWorker.controller) {
        acceptAndActivateUpdate();
        return;
      }
      function checkForUpdate() { registration.update().catch(function () {}); }
      if (variantMeta && navigator.serviceWorker.controller) navigator.serviceWorker.controller.postMessage({ type: 'OFFLINE_VARIANT', variant: variantMeta.content });
      checkForUpdate();
      document.addEventListener('visibilitychange', function () {
        if (document.visibilityState === 'visible') checkForUpdate();
      });
      window.addEventListener('online', checkForUpdate);
      window.setInterval(checkForUpdate, 60 * 60 * 1000);
      registration.addEventListener('updatefound', function () {
        var installing = registration.installing;
        if (!installing) return;
        installing.addEventListener('statechange', function () {
          if (installing.state === 'installed' && navigator.serviceWorker.controller) showUpdatePrompt(registration);
        });
      });
    }).catch(function () {});
  });
}

function reportBuild(response) {
  var pageStamp = document.body.dataset.buildStamp;
  var responseStamp = response.headers.get('X-Build');
  if (pageStamp && responseStamp && pageStamp !== responseStamp && !currentPageIsDirty()) {
    window.setTimeout(reloadAfterUpdate, 0);
  } else if (pageStamp && responseStamp && pageStamp !== responseStamp && !document.querySelector('[data-build-update]')) {
    var dock = document.getElementById('banner-dock');
    if (dock) {
      var notice = document.createElement('div');
      notice.className = 'site-banner site-banner-info';
      notice.setAttribute('data-build-update', '');
      var label = document.createElement('span');
      label.textContent = currentPageIsDirty() ? (dock.dataset.updateReload || dock.dataset.updateAvailable || '') : (dock.dataset.updateAvailable || '');
      var reload = document.createElement('button');
      reload.type = 'button';
      reload.className = 'btn btn-primary';
      reload.textContent = dock.dataset.updateNow || '';
      reload.addEventListener('click', function () {
        if (!currentPageIsDirty()) reloadAfterUpdate();
      });
      notice.append(label, reload);
      dock.appendChild(notice);
    }
  }
  return response;
}

var nativeFetch = window.fetch.bind(window);
function showReconnectBanner() {
  var dock = document.getElementById('banner-dock');
  if (!dock || dock.querySelector('[data-js-reconnecting]')) return;
  var banner = document.createElement('aside');
  banner.className = 'site-banner site-banner-warning';
  banner.setAttribute('data-js-reconnecting', '');
  banner.setAttribute('role', 'status');
  banner.textContent = dock.dataset.reconnecting || document.body.dataset.recoveryMessage || '';
  dock.appendChild(banner);
}

function clearReconnectBanner() {
  document.querySelectorAll('[data-js-reconnecting]').forEach(function (banner) { banner.remove(); });
}

function retryAfterMilliseconds(response) {
  var value = response && response.headers.get('Retry-After');
  if (!value) return 0;
  var seconds = Number(value);
  if (Number.isFinite(seconds)) return Math.max(0, seconds * 1000);
  var date = Date.parse(value);
  return Number.isFinite(date) ? Math.max(0, date - Date.now()) : 0;
}

function recoveryDelay(attempt) {
  var base = Math.min(30000, 1000 * Math.pow(2, Math.min(attempt, 5)));
  return Math.round(base * (0.75 + Math.random() * 0.5));
}

function waitForRecovery(milliseconds, signal) {
  return new Promise(function (resolve, reject) {
    if (signal && signal.aborted) {
      reject(signal.reason || new DOMException('The operation was aborted', 'AbortError'));
      return;
    }
    var timeout = window.setTimeout(function () {
      if (signal) signal.removeEventListener('abort', cancel);
      resolve();
    }, milliseconds);
    function cancel() {
      window.clearTimeout(timeout);
      signal.removeEventListener('abort', cancel);
      reject(signal.reason || new DOMException('The operation was aborted', 'AbortError'));
    }
    if (signal) signal.addEventListener('abort', cancel, { once: true });
  });
}

async function fetchWithRecovery(input, init) {
  var controller = new AbortController();
  var callerSignal = (init && init.signal) || (input instanceof Request ? input.signal : null);
  var cancelFromCaller = function () { controller.abort(callerSignal.reason); };
  if (callerSignal) {
    if (callerSignal.aborted) cancelFromCaller();
    else callerSignal.addEventListener('abort', cancelFromCaller, { once: true });
  }
  var options = Object.assign({}, init || {}, { signal: controller.signal });
  var timeout = window.setTimeout(function () { controller.abort(); }, 30000);
  try {
    return await nativeFetch(input, options);
  } finally {
    window.clearTimeout(timeout);
    if (callerSignal) callerSignal.removeEventListener('abort', cancelFromCaller);
  }
}

window.fetch = function (input, init) {
  var request = input instanceof Request ? input : new Request(input, init || {});
  var callerSignal = (init && init.signal) || request.signal;
  var retryable = request.method === 'GET';
  var attempt = 0;
  function run() {
    return fetchWithRecovery(request.clone(), init).then(function (response) {
      if (response.status !== 503) {
        clearReconnectBanner();
        return reportBuild(response);
      }
      showReconnectBanner();
      if (!retryable) return reportBuild(response);
      return waitForRecovery(Math.max(retryAfterMilliseconds(response), recoveryDelay(attempt++)), callerSignal).then(run);
    }).catch(function (error) {
      if (callerSignal && callerSignal.aborted) throw error;
      if (!retryable) throw error;
      showReconnectBanner();
      return waitForRecovery(recoveryDelay(attempt++), callerSignal).then(run);
    });
  }
  return run();
};
