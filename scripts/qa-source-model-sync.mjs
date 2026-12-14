import assert from 'node:assert/strict';
import {mkdirSync, readFileSync} from 'node:fs';
import {createServer} from 'node:http';
import {resolve} from 'node:path';
import {chromium} from 'playwright';
import {startIsolated} from './qa-source-core.mjs';

const root = resolve(import.meta.dirname, '..');
const app = await startIsolated(resolve(root, process.argv[2] || 'src-tauri/binaries/uni-switch-core-x86_64-pc-windows-msvc.exe'));
let expanded = false;
const upstream = createServer((request, response) => {
  const premium = request.headers.authorization === 'Bearer qa-premium';
  const models = ['qa-old', premium ? 'qa-pro' : 'qa-basic'];
  if (expanded) models.push('qa-new');
  response.setHeader('Content-Type', 'application/json');
  response.end(JSON.stringify({data: models.map(id => ({id}))}));
});
let browser;
try {
  await new Promise(ready => upstream.listen(0, '127.0.0.1', ready));
  await app.wait(() => !!app.ready());
  const directory = resolve(app.home, '.zcode/v2');
  mkdirSync(directory, {recursive: true});
  browser = await chromium.launch({channel: 'chromium'});
  const page = await browser.newPage({viewport: {width: 1120, height: 780}});
  const errors = [];
  let groupWrites = 0;
  await page.route('**/api/provider/accountmodels', async route => {
    groupWrites++;
    const response = await route.fetch();
    await new Promise(ready => setTimeout(ready, 350));
    await route.fulfill({response});
  });
  page.on('pageerror', error => errors.push(error.message));
  const url = new URL(app.ready().url);
  url.searchParams.set('locale', 'zh');
  await page.goto(url.href);
  const post = async (path, data) => {
    const response = await page.request.post(new URL(`/api/${path}`, url).href, {data});
    assert.ok(response.ok(), `${path}: ${response.status()}`);
    return response.json();
  };
  const id = 'qa-relay';
  await post('provider/save', {id, name: id, new: true, key: 'qa-basic', keyName: 'Basic', keyGroups: true,
    chat: `http://127.0.0.1:${upstream.address().port}/v1`, models: ['qa-old']});
  const saved = await post('keys/add', {id, key: 'qa-premium', name: 'Premium', keyGroups: true});
  const [basic, premium] = saved.providers.find(item => item.id === id).keyList;
  const old = `${id}/~key/${basic.id}/qa-old`;
  for (const client of ['codex', 'zcode']) {
    await post(`agents/use-provider/${client}`, {provider: id, model: old});
    await post(`agent-models/${client}`, {only: true});
    await post(`agent-models/${client}`, {shown: [old]});
  }
  const read = path => JSON.parse(readFileSync(path, 'utf8'));
  const codex = () => read(resolve(app.home, '.codex/uni-switch-models.json')).models.map(model => model.slug);
  const zcode = () => read(resolve(directory, 'provider_config.json')).config.providerConfigRules.providerRules
    .find(rule => rule.providerId === 'uni-switch').config.personalModelIds;
  const edit = async client => {
    await page.locator(`[data-uni-client="${client}"]`).click();
    await page.locator(`.provider[data-id="${id}"] .uni-edit`).click();
  };
  const save = async () => {
    await page.locator('.editor .bar .primary').last().click();
    await page.waitForFunction(() => !editing);
  };
  expanded = true;
  await page.reload();
  await page.waitForFunction(() => !!providers);
  await edit('zcode');
  await page.locator('.editor .models .fetch-models').click();
  await page.locator('.editor .models [data-model="qa-new"]').click();
  await save();
  await app.wait(() => zcode().filter(name => name.includes('qa-new')).length === 2, 10000);
  assert.deepEqual(codex(), [old]);
  assert.equal(zcode().length, 3);
  await edit('zcode');
  await page.locator(`[data-account-id="${premium.id}"] .amodels`).click();
  const group = page.locator('.acct-models');
  assert.equal(await group.getByText('qa-basic', {exact: true}).count(), 0);
  await group.getByText('qa-pro', {exact: true}).click();
  await group.locator('.primary').click();
  await app.wait(() => zcode().some(name => name.includes('qa-pro · Premium')), 10000);
  await save();
  assert.equal(groupWrites, 1);
  await edit('codex');
  await page.locator(`[data-account-id="${basic.id}"] .amodels`).click();
  await group.getByText('qa-basic', {exact: true}).click();
  await save();
  await app.wait(() => codex().includes(`${id}/~key/${basic.id}/qa-basic`), 10000);
  assert.equal(codex().length, 2);
  assert.ok(codex().includes(old));
  assert.ok(!zcode().some(name => name.includes('qa-basic')));
  assert.equal(groupWrites, 2);
  assert.ok(zcode().some(name => name.includes('qa-pro · Premium')));
  assert.ok(readFileSync(resolve(directory, 'config.json'), 'utf8').includes('qa-pro · Premium'));
  assert.deepEqual(errors, []);
  console.log('ZCode and Codex model sync passed with both save buttons');
} finally {
  await browser?.close();
  upstream.close();
  await app.stop();
}
