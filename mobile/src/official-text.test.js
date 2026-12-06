import {test} from 'node:test';
import assert from 'node:assert/strict';
import {officialTextDraft, officialTextRecipients} from './official-text.js';

test('official text draft uses the game site and local arrival time', () => {
 assert.equal(officialTextDraft({Site:'Mill Creek High',Time:'6:00 PM'}),
  'See you at Mill Creek High at 5:00 PM. Please confirm.');
 assert.equal(officialTextDraft({Site:'Mill Creek High',Time:'12:30 AM'}),
  'See you at Mill Creek High at 11:30 PM the day before the game. Please confirm.');
 assert.equal(officialTextDraft({Site:'Mill Creek High',Time:'12:30 PM'}),
  'See you at Mill Creek High at 11:30 AM. Please confirm.');
 assert.equal(officialTextDraft({Site:'Mill Creek High',Time:''}), '');
 assert.equal(officialTextDraft({Site:'x'.repeat(500),Time:'6:00 PM'}), '');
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
