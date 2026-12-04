import {test} from 'node:test';
import assert from 'node:assert/strict';
import {countPendingGames,pendingGameWindow} from './pending-games.js';

test('seven-day window uses Eastern dates and crosses daylight saving and year boundaries',()=>{
 assert.deepEqual(pendingGameWindow(new Date('2026-03-08T04:59:00Z')),
  {today:'2026-03-07',tomorrow:'2026-03-08',through:'2026-03-13'});
 assert.deepEqual(pendingGameWindow(new Date('2026-12-31T16:00:00Z')),
  {today:'2026-12-31',tomorrow:'2027-01-01',through:'2027-01-06'});
});

test('counts individual pending games through the seventh calendar day',()=>{
 const window={today:'2026-03-07',tomorrow:'2026-03-08',through:'2026-03-13'};
 const assignment=(date,count,status='Pending')=>({Date:date,NumOfGames:count,Status:status});
 assert.deepEqual(countPendingGames([
  assignment('3/6/2026 (Fri)',20),
  assignment('3/7/2026 (Sat)',2),
  assignment('3/8/2026 (Sun)',3),
  assignment('3/9/2026 (Mon)',7,'Completed'),
  assignment('3/13/2026 (Fri)',4),
  assignment('3/14/2026 (Sat)',10)
 ],window),{today:2,tomorrow:3,week:9});
 assert.deepEqual(countPendingGames([],window),{today:0,tomorrow:0,week:0});
});
