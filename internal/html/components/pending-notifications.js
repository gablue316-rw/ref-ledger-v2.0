// Shared by the browser and the Capacitor bundle. The caller supplies its authenticated transport.
export function pendingNotifications(root, request, mobile = false, device) {
  root.innerHTML = `
    <label class="notify-enable"><input type="checkbox"> Enable notifications</label>
    <fieldset><legend>Notification method</legend>
      <div class="notify-options">
        <label><input type="radio" name="delivery" value="email"> Email</label>
        <label><input type="radio" name="delivery" value="android"> ${mobile ? 'Android' : 'Android notification'}</label>
        <label><input type="radio" name="delivery" value="both"> Both${mobile ? '' : ' (email and Android)'}</label>
      </div>
    </fieldset>
    <div class="${mobile ? 'settings-sport-actions' : 'role-actions'}">
      <button type="button" class="${mobile ? '' : 'btn btn-primary'}" data-save>Save${mobile ? ' notifications' : ''}</button>
      <button type="button" class="${mobile ? 'secondary' : 'btn btn-secondary'}" data-cancel>Cancel</button>
    </div>
    <p data-warning hidden></p>
    <div role="status"  aria-live="polite"></div>`;
  const find = selector => root.querySelector(selector);
  const enabled = find('input'), status = find('[role=status]');
  const save = find('[data-save]'), cancel = find('[data-cancel]');
  if (mobile) save.before(cancel);
  let saved, busy = false, writable = !mobile, generation = 0;
  function message(text, error = false) {
    status.textContent = text;
    status.className = error ? 'notify-error' : 'notify-success';
  }
  function sync() {
    const locked = !saved || busy || !writable;
    enabled.disabled = save.disabled = cancel.disabled = locked;
    const warning = find('[data-warning]');
    const method = find('input[type=radio]:checked')?.value;
    const warnings = [];
    if (enabled.checked && saved?.emailAvailable === false && method !== 'android')
      warnings.push('Email delivery is unavailable on this server.');
    if (enabled.checked && saved?.pushAvailable === false && method !== 'email')
      warnings.push('Android push delivery is unavailable on this server.');
    warning.textContent = warnings.join(' ');
    warning.hidden = !warning.textContent;
    find('fieldset').disabled = locked || !enabled.checked;
  }
  function restore() {
    enabled.checked = saved?.enabled ?? false;
    for (const radio of root.querySelectorAll('input[type=radio]')) {
      radio.checked = radio.value === (saved?.method || 'email');
    }
    message('');
    sync();
  }
  async function update(payload) {
    const current = ++generation;
    busy = true;
    sync();
    message(payload ? 'Saving…' : 'Loading…');
    try {
      if (device && payload?.enabled && payload.method !== 'email') {
        if (!await device.registerReminders(true)) {
          if (current === generation) message('Couldn’t register this phone. Check Firebase setup, connectivity and Android notification permission.', true);
          return;
        }
        if (current !== generation) return;
      }
      const response = await request(payload);
      if (current !== generation) return;
      const data = response.data;
      if (response.status !== 200 || typeof data?.enabled !== 'boolean' ||
          !['email','android','both'].includes(data.method)) throw new Error();
      saved = data;
      restore();
      if (payload) message('✓ Notification settings saved.');
    } catch {
      if (current === generation) message(payload ?
        'Couldn’t confirm your changes. Reload settings to check before trying again.' :
        'Couldn’t load notifications. Reopen Settings to retry.', true);
    } finally {
      if (current === generation) { busy = false; sync(); }
    }
  }
  root.onchange = () => { message(''); sync(); };
  cancel.onclick = restore;
  save.onclick = () => update({enabled:enabled.checked, method:find('input:checked[type=radio]').value});
  restore();
  return {
    load() { if (!busy) return update(); },
    setCanWrite(value) { writable = value; sync(); },
    clear() { generation++; saved = undefined; busy = writable = false; restore(); }
  };
}
