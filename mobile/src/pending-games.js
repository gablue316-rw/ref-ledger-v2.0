import {inputDate} from './game-data.js';

const easternDate = new Intl.DateTimeFormat('en-US', {
 timeZone:'America/New_York', year:'numeric', month:'2-digit', day:'2-digit'
});

export function pendingGameWindow(now=new Date()){
 const today=inputDate(easternDate.format(now));
 const date=new Date(today);
 const after=days=>{
  const next=new Date(date);
  next.setUTCDate(next.getUTCDate()+days);
  return next.toISOString().slice(0,10);
 };
 return {today,tomorrow:after(1),through:after(6)};
}

export function countPendingGames(games,{today,tomorrow,through}){
 const counts={today:0,tomorrow:0,week:0};
 for(const game of games){
  if(game.Status!=='Pending')continue;
  // The dashboard appends a weekday to the recorded game date.
  const date=inputDate(game.Date.split(' ')[0]);
  if(date<today||date>through)continue;
  const gamesInAssignment=Number(game.NumOfGames);
  if(!Number.isFinite(gamesInAssignment)||gamesInAssignment<1)continue;
  counts.week+=gamesInAssignment;
  if(date===today)counts.today+=gamesInAssignment;
  if(date===tomorrow)counts.tomorrow+=gamesInAssignment;
 }
 return counts;
}
