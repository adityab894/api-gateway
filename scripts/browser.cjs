// Local dashboard smoke test using the private fixture from check.ps1.
const { chromium } = require('../bin/webtools/node_modules/playwright-core');
const assert = require('node:assert/strict');
const path = require('node:path');
(async () => {
  const browser = await chromium.launch({channel:'chrome',headless:true});
  try {
    const page = await browser.newPage({viewport:{width:1440,height:960}});
    const errors = [];
    page.on('pageerror',err=>errors.push(err.message));
    page.setDefaultTimeout(12000);
    const base='http://127.0.0.1:'+process.env.PORT;
    await page.goto(base);
    const shot = name=>page.screenshot({path:path.join(process.env.SS_TEST_SHOTS,name+'.png'),fullPage:true});
    await shot('login');
    async function login(role) {
      await page.fill('#key',process.env['TEST_'+role]);
      await page.click('#access button');
      await page.waitForSelector('#shell');
      if(await page.inputValue('#change')!=='API-109') await page.selectOption('#change','API-109');
      await page.waitForFunction(()=>document.querySelector('#sync').textContent.startsWith('Updated'));
    }
    const nav = p=>page.click('a[href="#'+p+'"]');
    await login('VIEWER');
    await page.waitForSelector('.plot');
    await shot('overview');
    await nav('Services');
    await page.fill('#find','billing');
    assert.equal(await page.locator('tbody tr').count(),1);
    assert.equal(await page.locator('[data-edit]').count(),0);
    await nav('References');
    await page.getByText('api:checkout-east',{exact:true}).first().waitFor();
    await nav('Monitoring');
    await page.getByText('Asset health').waitFor();
    await nav('Gate');
    await page.getByText('Blocking conditions').waitFor();
    await page.selectOption('#change','EVT-102');
    await page.getByText('event://billing/payment.v1',{exact:true}).waitFor();
    await page.click('#logout');
    async function edit(role,status) {
      await login(role);
      await nav('Approvals');
      await page.locator('tr').filter({hasText:'billing-service'}).locator('button').click();
      await page.selectOption('#status',status);
      await page.click('#transition .primary');
      await page.locator('tr').filter({hasText:'billing-service'}).getByText(status,{exact:true}).waitFor();
    }
    await edit('OPERATOR','migrated');
    await page.click('#logout');
    await edit('APPROVER','waived');
    await nav('Audit');
    await page.getByText('ss_approver',{exact:true}).first().waitFor();
    await page.getByText('ss_operator',{exact:true}).first().waitFor();
    await page.setViewportSize({width:390,height:844});
    await nav('Overview');
    await page.waitForSelector('.plot');
    assert(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
    await shot('mobile');
    assert.deepEqual(errors,[]);
    console.log('Chrome passed: navigation, filtering, telemetry, roles, audit, mobile layout');
  } finally {await browser.close()}
})().catch(err=>{console.error(err);process.exitCode=1});
