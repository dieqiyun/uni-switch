import assert from 'node:assert/strict';
import {resolve} from 'node:path';
import {chromium, webkit} from 'playwright';
import {startIsolated} from './qa-source-core.mjs';

const root = resolve(import.meta.dirname, '..');
const platform = {win32:'pc-windows-msvc.exe', darwin:'apple-darwin', linux:'unknown-linux-gnu'}[process.platform];
const binary = resolve(root, `src-tauri/binaries/uni-switch-core-${process.arch === 'arm64' ? 'aarch64' : 'x86_64'}-${platform}`);
const app = await startIsolated(binary);
const providerID = 'layout-qa';
const longName = 'QA-International-'.repeat(8);
const longModel = 'Model · 分组 · '+longName;
try {
  await app.wait(() => !!app.ready());
  for (const [engine, launcher] of [['chromium', chromium], ['webkit', webkit]]) {
    const browser = await launcher.launch(engine === 'chromium' ? {channel:'chromium'} : {});
    try {
      for (const locale of ['zh', 'de', 'en', 'ja', 'zh-TW']) {
        const page = await browser.newPage({reducedMotion:'reduce'});
        try {
          const url = new URL(app.ready().url);
          url.searchParams.set('locale',locale);
          await page.goto(url.href);
          await page.waitForFunction(() => !!providers);
          await page.evaluate(async ({id, name}) => {
            if (!providers.providers.some(p => p.id === id)) {
              await api('provider/save', {new:true, id, name, chat:'http://127.0.0.1:9/v1', key:'synthetic-layout', models:['test-model']});
              await loadProviders();
              renderProviders();
            }
          }, {id:providerID,name:longName});
          await page.route('**/api/agents/provider-models/**', route => route.fulfill({json:[{value:'test-model',label:longModel},{value:'second',label:'Second'}]}));
          for (const [width,height,client] of [[1120,780,'codex'],[760,600,'claude'],[390,530,'claude']]) {
            await page.setViewportSize({width,height});
            await page.locator(`[data-uni-client="${client}"]`).dispatchEvent('click');
            const use = page.locator(`[data-id="${providerID}"] .uni-use`);
            await use.click();
            const dialog = page.getByRole('dialog');
            const pick = dialog.getByRole('combobox');
            await pick.waitFor();
            await page.evaluate(()=>renderProviders(true));
            await dialog.evaluate(async d=>{await Promise.allSettled([...d.getAnimations(),...d.parentElement.getAnimations()].map(a=>a.finished));});
            const rect = async loc => loc.boundingBox();
            const [box,title,label,field,bar] = await Promise.all([dialog,dialog.locator('#modalTitle'),dialog.locator('label[for="uniProviderModel"]'),pick,dialog.locator('.bar')].map(rect));
            if (engine === 'chromium' && locale === 'zh') await dialog.screenshot({path:resolve(root,`.qa/dialog-model-${width}.png`)});
            assert.ok(title.y+title.height <= label.y+1 && label.y+label.height <= field.y+1,'title, label and model must occupy separate rows');
            assert.ok(Math.abs(field.x-label.x)<2 && field.width>=box.width-58,'model control fills the field area');
            assert.ok(field.y+field.height<=bar.y+1 && bar.y+bar.height<=height+1,'footer remains visible');
            assert.ok(await dialog.evaluate(d=>d.scrollWidth<=d.clientWidth+1 && d.querySelector('.ebody').scrollWidth<=d.querySelector('.ebody').clientWidth+1),'no clipped content');
            assert.ok(await pick.evaluate(e=>e===document.activeElement));
            await pick.selectOption('second');
            await page.keyboard.press('Escape');
            await dialog.waitFor({state:'hidden'});
            assert.equal(await page.evaluate(()=>document.activeElement?.dataset.focusKey),'use-provider-'+providerID,'Escape restores focus to the provider action');
          }
          for (const show of ['notices','provider']) {
            if (show==='notices') await page.evaluate(()=>showNotices());
            else await page.locator('.uni-custom-add').click();
            const dialog=page.getByRole('dialog');
            await dialog.locator('.ehead').waitFor();
            const overflow=await dialog.evaluate(d=>[d,...d.querySelectorAll('.ehead,.ebody,.bar')].filter(el=>el.scrollWidth>el.clientWidth+1).map(el=>({region:el.className,extra:el.scrollWidth-el.clientWidth,offenders:[...el.querySelectorAll('*')].filter(n=>n.getBoundingClientRect().right>el.getBoundingClientRect().right+1).slice(0,12).map(n=>[n.parentElement.className,n.textContent.slice(0,52),n.clientWidth])})));
            assert.deepEqual(overflow,[],'compact dialog fits: '+show);
            await page.keyboard.press('Escape');
            await dialog.waitFor({state:'hidden'});
          }
          console.log(`${engine}/${locale}: model picker, provider editor and notices passed`);
        } finally { await page.close(); }
      }
    } finally { await browser.close(); }
  }
} finally { await app.stop(); }
