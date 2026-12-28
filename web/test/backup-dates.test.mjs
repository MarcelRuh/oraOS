import { test } from 'node:test'
import assert from 'node:assert/strict'
import { archiveTime, backupsByDate, reclaimable } from '../src/lib/backupDates.ts'
import { normalize, planProblem, samePlan } from '../src/lib/fileSync.ts'

test('Restore uses the newest complete archive up to local midnight, including encrypted backups', () => {
  function item(localDate) {
    const utc = new Date(localDate).toISOString().slice(0,19).replaceAll(/[-:]/g,'').replace('T','-')
    return {path:'oraos-files-' + utc + '-abcdef0123456789.tar.gz.age'}
  }
  const last = item('2026-03-29T23:59:59')
  const entries = [item('2026-03-30T00:00:00'), item('2026-03-29T00:00:00'),last]
  assert.deepEqual(backupsByDate(entries,'2026-03-29'),[last])
  assert.deepEqual(backupsByDate(entries,'2026-03-28'),[])
  assert.equal(backupsByDate(entries,'').length,3)
  assert.equal(archiveTime('oraos-files-20260229-125959-abcdef0123456789.tar.gz'),undefined)
  assert.equal(archiveTime('oraos-files-20260228-125959-abcdef0123456789.tar.gz').toISOString(),'2026-02-28T12:59:59.000Z')
})

test('Keep one file per duplicate group', () => {
  assert.equal(reclaimable([{paths:['a','b','c'],bytes:45},{paths:['f','g'],bytes:99}]),189)
})

test('Catalog and ejection force full verification, scheduling fields participate in dirty state', () => {
  const base = {revision:'1',time:'23:00',source:'/DATA/data',mode:'copy',daily:true,onConnect:false,spread:false,targets:['@backup:test']}
  const plan = normalize({...base, until:'03:00',quick:true,eject:true,catalog:true,streamMiB:4,checkDays:2})
  assert.equal(plan.quick,false)
  assert.equal(plan.eject,true)
  assert.equal(normalize({...plan, targets:['/tank/copy']}).eject,false)
  assert.equal(normalize({...plan, catalog:false}).checkDays,0)
  for(const key of ['until','streamMiB','checkDays','catalog','eject']) assert.equal(samePlan(plan,{...plan,[key]:undefined}),false)
  const translate = de => de
  assert.equal(planProblem(plan, translate),undefined)
  for (const patch of [{until:plan.time},{streamMiB:12.5},{checkDays:366}]) assert.ok(planProblem({...plan,...patch},translate))
})
