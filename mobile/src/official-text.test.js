import {test} from 'node:test';
import assert from 'node:assert/strict';
import {officialContactLookup, officialTextDraft, officialTextRecipients} from './official-text.js';

test('official text draft uses the Eastern arrival date and relative wording', () => {
 const now = new Date('2026-12-07T02:00:00Z'); // Still Sunday in Eastern time.
 const game = {Site:'Mill Creek High School',Time:'6:00 PM'};
 assert.equal(officialTextDraft({...game,Date:'12/6/2026 (Sun)'},now),
  'See you at Mill Creek High School today at 5:00 PM. Please confirm.');
 assert.equal(officialTextDraft({...game,Date:'12/7/2026 (Mon)'},now),
  'See you at Mill Creek High School tomorrow at 5:00 PM. Please confirm.');
 assert.equal(officialTextDraft({...game,Date:'12/8/2026 (Tue)'},now),
  'See you at Mill Creek High School, Tuesday, Dec 8, 2026 at 5:00 PM. Please confirm.');
 assert.equal(officialTextDraft({...game,Date:'12/7/2026',Time:'12:30 AM'},now),
  'See you at Mill Creek High School today at 11:30 PM. Please confirm.');
 assert.equal(officialTextDraft({...game,Date:'2/30/2026'},now), '');
 assert.equal(officialTextDraft({...game,Date:'12/6/2026',Time:''},now), '');
 assert.equal(officialTextDraft({...game,Date:'12/6/2026',Site:'x'.repeat(500)},now), '');
});

test('SMS recipients use assigned IDs, skip missing numbers, and deduplicate shared numbers', () => {
 const directory = [
  {Id:12,FirstName:'First',LastName:'Official',Phone:'(404) 555-0100'},
  {Id:23,FirstName:'Second',LastName:'Official',Phone:'+1 404 555 0100'},
  {Id:34,FirstName:'Third',LastName:'Official',Phone:'invalid'},
  {Id:45,FirstName:'Unassigned',LastName:'Official',Phone:'+1 404 555 0101'}
 ];
 const assignments = [{officialId:'12'}, {officialId:'23'}, {officialId:'34'}, {officialId:'99'}];
 assert.deepEqual(officialTextRecipients(assignments,directory), {
  recipients:[{phone:'+14045550100',name:'First Official'}],missing:2
 });
});

test('individual contact lookup handles legacy names and rejects ambiguous, invalid and unassigned contacts', () => {
 const findContact = officialContactLookup([
  {Id:12,FirstName:'Alex',LastName:'Official',Phone:'(404) 555-0100'},
  {Id:23,FirstName:'Pat',LastName:'Official',Phone:'+1 770 555 0100'},
  {Id:34,FirstName:'Pat',LastName:'Official',Phone:'invalid'},
  {Id:45,FirstName:'Sam',LastName:'Official',Phone:'770-555-0100 ext. 7'}
 ]);
 assert.deepEqual(findContact({name:' alex official '}), {phone:'+14045550100',name:'Alex Official'});
 assert.deepEqual(findContact({officialId:'23',name:'Pat Official'}), {phone:'+17705550100',name:'Pat Official'});
 assert.equal(findContact({name:'Pat Official'}), null);
 assert.equal(findContact({officialId:'45'}), null);
 assert.equal(findContact({officialId:'12',name:'Unassigned'}), null);
 assert.equal(findContact({officialId:'99',name:'Alex Official'}), null);
});
