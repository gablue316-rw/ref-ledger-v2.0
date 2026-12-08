import {Capacitor, registerPlugin} from '@capacitor/core';

const smsComposer = registerPlugin('SmsComposer');
const phonePattern = /^\+[1-9]\d{7,14}$/;
const textLimit = 500;
export const minimumGroupTextRecipients = 3;
export const groupTextRequirement = "Group text requires three officials with distinct phone numbers.";

export function smsPhone(value) {
 const raw = String(value ?? '').trim();
 if (!/^\+?[\d().\s-]+$/.test(raw)) return '';
 const digits = raw.replace(/\D/g, '');
 if (raw.startsWith('+') && !digits.startsWith('1')) {
  return phonePattern.test('+' + digits) ? '+' + digits : '';
 }
 if (!raw.startsWith('+') && /^[2-9]\d{2}[2-9]\d{6}$/.test(digits)) return '+1' + digits;
 return /^1[2-9]\d{2}[2-9]\d{6}$/.test(digits) ? '+' + digits : '';
}

export function officialContactLookup(directory) {
 const byId = new Map();
 const byName = new Map();
 const nameKey = name => String(name ?? '').trim().toLowerCase();
 for (const official of directory) {
  const name = [official.FirstName, official.LastName].filter(Boolean).join(' ');
  const contact = {name, phone: smsPhone(official.Phone)};
  byId.set(String(official.Id), contact);
  const key = nameKey(name);
  byName.set(key, byName.has(key) ? null : contact);
 }
 return assignment => {
  const contact = assignment.officialId ? byId.get(String(assignment.officialId)) : byName.get(nameKey(assignment.name));
  if (!contact?.phone || nameKey(assignment.name) === 'unassigned') return null;
  return {phone: contact.phone, name: contact.name || assignment.name || contact.phone};
 };
}

export function officialTextRecipients(assignments, directory) {
 return textRecipientsFromContacts(assignments, officialContactLookup(directory));
}

export function textRecipientsFromContacts(assignments, findContact) {
 const recipients = new Map();
 let missing = 0;
 for (const assignment of assignments) {
  const contact = findContact(assignment);
  if (!contact) {
   missing++;
   continue;
  }
  if (!recipients.has(contact.phone)) recipients.set(contact.phone, contact);
 }
 return {recipients: [...recipients.values()], missing};
}

export function officialTextDraft(game, now = new Date()) {
 const site = String(game.Site ?? '').trim();
 const time = /^(1[0-2]|[1-9]):([0-5]\d) (AM|PM)$/i.exec(String(game.Time ?? '').trim());
 const date = /^(\d{1,2})\/(\d{1,2})\/(\d{4})(?:\s|$)/.exec(String(game.Date ?? '').trim());
 if (!site || !time || !date) return '';

 const [, hour, minutes, period] = time;
 const startHour = Number(hour) % 12 + (period.toUpperCase() === 'PM' ? 12 : 0);
 const arrivalHour = (startHour + 23) % 24;
 const arrivalTime = `${arrivalHour % 12 || 12}:${minutes} ${arrivalHour < 12 ? 'AM' : 'PM'}`;
 const [, month, day, year] = date;
 // Use UTC for calendar arithmetic so daylight saving cannot shift the day.
 const arrival = new Date(Date.UTC(Number(year), Number(month) - 1, Number(day)));
 if (arrival.getUTCMonth() + 1 !== Number(month) || arrival.getUTCDate() !== Number(day)) return '';
 if (startHour === 0) arrival.setUTCDate(arrival.getUTCDate() - 1);

 const easternToday = new Intl.DateTimeFormat('en-US', {timeZone: 'America/New_York'}).format(now);
 const [currentMonth, currentDay, currentYear] = easternToday.split('/').map(Number);
 const today = Date.UTC(currentYear, currentMonth - 1, currentDay);
 const tomorrow = new Date(today);
 tomorrow.setUTCDate(tomorrow.getUTCDate() + 1);
 let when;
 if (arrival.getTime() === today) {
  when = ' today';
 } else if (arrival.getTime() === tomorrow.getTime()) {
  when = ' tomorrow';
 } else {
  const formatted = new Intl.DateTimeFormat('en-US', {
   timeZone: 'UTC', weekday: 'long', month: 'short', day: 'numeric', year: 'numeric'
  }).format(arrival);
  when = `, ${formatted}`;
 }
 const draft = `See you at ${site}${when} at ${arrivalTime}. Please confirm.`;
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
 const title = dialog.querySelector('h2');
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
  openIndividual(person, game) {
   if (dialog.open) return;
   request++;
   sending = false;
   recipients = [person];
   title.textContent = game ? 'Text official' : 'Text assignor';
   recipient.replaceChildren(new Option(person.name, person.phone));
   message.value = game ? officialTextDraft(game) : '';
   status.textContent = '';
   update();
   dialog.showModal();
  },
  async open(game, assignments) {
   if (dialog.open) return;
   const current = ++request;
   sending = false;
   recipients = [];
   title.textContent = 'Text officials';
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
    if (recipients.length < minimumGroupTextRecipients) {
     recipients = [];
     status.textContent = groupTextRequirement;
    } else {
     for (const person of recipients) recipient.add(new Option(person.name, person.phone));
     status.textContent = result.missing
      ? `Officials without a valid phone number: ${result.missing}.`
      : '';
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
