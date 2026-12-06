import {Capacitor, registerPlugin} from '@capacitor/core';

const smsComposer = registerPlugin('SmsComposer');
const phonePattern = /^\+[1-9]\d{7,14}$/;
const textLimit = 500;

function smsPhone(value) {
 const raw = String(value ?? '').trim();
 if (!/^\+?[\d().\s-]+$/.test(raw)) return '';
 const digits = raw.replace(/\D/g, '');
 if (raw.startsWith('+') && !digits.startsWith('1')) {
  return phonePattern.test('+' + digits) ? '+' + digits : '';
 }
 if (!raw.startsWith('+') && /^[2-9]\d{2}[2-9]\d{6}$/.test(digits)) return '+1' + digits;
 return /^1[2-9]\d{2}[2-9]\d{6}$/.test(digits) ? '+' + digits : '';
}

export function officialTextRecipients(assignments, directory) {
 const officials = new Map(directory.map(official => [String(official.Id), official]));
 const recipients = new Map();
 let missing = 0;
 for (const assignment of assignments) {
  const official = officials.get(String(assignment.officialId));
  const phone = smsPhone(official?.Phone);
  if (!phone) {
   missing++;
   continue;
  }
  if (!recipients.has(phone)) {
   const name = [official.FirstName, official.LastName].filter(Boolean).join(' ');
   recipients.set(phone, {phone, name: name || assignment.name || phone});
  }
 }
 return {recipients: [...recipients.values()], missing};
}

export function officialTextDraft(game) {
 const site = String(game.Site ?? '').trim();
 const time = /^(1[0-2]|[1-9]):([0-5]\d) (AM|PM)$/i.exec(String(game.Time ?? '').trim());
 if (!site || !time) return '';

 const [, hour, minutes, period] = time;
 const startHour = Number(hour) % 12 + (period.toUpperCase() === 'PM' ? 12 : 0);
 const arrivalHour = (startHour + 23) % 24;
 const arrivalTime = `${arrivalHour % 12 || 12}:${minutes} ${arrivalHour < 12 ? 'AM' : 'PM'}`;
 const day = startHour === 0 ? ' the day before the game' : '';
 const draft = `See you at ${site} at ${arrivalTime}${day}. Please confirm.`;
 return draft.length <= textLimit ? draft : '';
}

async function openMessagingApp(recipients, message) {
 if (Capacitor.getPlatform() === 'android') {
  await smsComposer.open({recipients, message});
  return;
 }
 const phones = recipients.join(',');
 const body = encodeURIComponent(message);
 const apple = Capacitor.getPlatform() === 'ios' || /iPhone|iPad|iPod/.test(navigator.userAgent) ||
  (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);
 window.location.href = apple ? `sms://open?addresses=${phones};?&body=${body}` : `sms:${phones}?body=${body}`;
}

export function createOfficialText(dialog, loadOfficials) {
 const form = dialog.querySelector('form');
 const {recipient, message, send, cancel} = form.elements;
 const count = dialog.querySelector('[data-text-count]');
 const status = dialog.querySelector('[role="status"]');
 let request = 0;
 let recipients = [];
 let sending = false;

 function update() {
  count.textContent = `${message.value.length}/${textLimit}`;
  recipient.disabled = sending || !recipients.length;
  send.disabled = sending || !recipients.length || !message.value.trim() || message.value.length > textLimit;
 }

 cancel.onclick = () => dialog.close();
 message.oninput = update;
 form.onsubmit = async event => {
  event.preventDefault();
  if (send.disabled) return;
  const current = request;
  sending = true;
  update();
  try {
   const phones = recipient.value ? [recipient.value] : recipients.map(person => person.phone);
   await openMessagingApp(phones, message.value);
   if (current === request && dialog.open) dialog.close();
  } catch {
   if (current === request && dialog.open) {
    status.textContent = 'Unable to open the messaging app. Check that an SMS app is installed and try again.';
   }
  } finally {
   if (current === request) {
    sending = false;
    update();
   }
  }
 };

 return {
  close() {
   request++;
   if (dialog.open) dialog.close();
  },
  async open(game, assignments) {
   if (dialog.open) return;
   const current = ++request;
   sending = false;
   recipients = [];
   recipient.replaceChildren(new Option('All available officials', ''));
   message.value = officialTextDraft(game);
   status.textContent = 'Loading officials’ phone numbers…';
   update();
   dialog.showModal();
   try {
    const directory = await loadOfficials();
    if (current !== request || !dialog.open) return;
    const result = officialTextRecipients(assignments, directory);
    recipients = result.recipients;
    if (recipients.length) {
     for (const person of recipients) recipient.add(new Option(person.name, person.phone));
     status.textContent = result.missing
      ? `Officials without a valid phone number: ${result.missing}.`
      : '';
    } else {
     status.textContent = 'No assigned officials have a valid phone number.';
    }
    update();
   } catch {
    if (current === request && dialog.open) {
     status.textContent = 'Unable to load officials. Close this window and try again.';
    }
   }
  }
 };
}
