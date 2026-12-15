import {Capacitor, registerPlugin} from '@capacitor/core';
import {apiRequest} from './auth.js';
import {config} from './config.js';

const push = registerPlugin('GamePush');
const endpoint = new URL('/api/mobile/settings/device', config.apiBase).href;
let generation = 0;
let registered = '';

export async function registerReminders(prompt = false) {
  if (Capacitor.getPlatform() !== 'android') return false;
  const current = generation;
  try {
    if (!prompt) {
      const prefs = await apiRequest(new URL('/api/mobile/settings/notifications', config.apiBase).href);
      if (current !== generation || prefs.status !== 200 || !prefs.data.enabled ||
          prefs.data.method === 'email') return false;
    }
    const device = await push.registerDevice({prompt});
    if (current !== generation) return false;
    if (!prompt && registered === device.token) return true;
    const result = await apiRequest(endpoint, 'POST', device);
    if (current !== generation || result.status !== 204) return false;
    registered = device.token;
    return true;
  } catch {
    return false;
  }
}

// Forget the binding locally even when the server is unreachable. An old
// message cannot be shown after sign-out or to the next account on the phone.
export async function clearReminders(unregister = false) {
  generation++;
  registered = '';
  if (Capacitor.getPlatform() !== 'android') return;
  try {
    const {binding} = await push.forgetDevice();
    if (binding && unregister) await apiRequest(endpoint, 'POST', {binding,remove:true}, {}, 5000);
  } catch {
    console.warn('Could not confirm removal of this reminder device.');
  }
}
