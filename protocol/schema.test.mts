import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { Ajv } from 'ajv'
const schema=JSON.parse(readFileSync(new URL('./schema.json',import.meta.url),'utf8'))
const ajv=new Ajv({strict:false}); ajv.addSchema(schema,'protocol')
function validator(path: string) {
 const check = ajv.getSchema(path)
 assert.ok(check, 'Missing schema ' + path)
 return check
}
const cases={'runner-knowledge-poll':'RunnerPoll','runner-knowledge-result':'KnowledgeResult','run-receipt':'RunReceipt','runner-output-poll':'RunnerPoll','runner-output-page':'OutputPage','contact-directory':'ContactDirectory','contact-messages':'ContactMessages','user-request':'ChatSubmission','runner-request':'ChatRequest','tool-results':'ChatRequest','requires-action':'ChatResponse','completed':'ChatResponse','stream-event':'StreamEvent','model-retry':'StreamEvent','context-usage':'StreamEvent','runner-registration':'RunnerInfo','runner-poll':'RunnerPoll','runner-workspace-listing':'WorkspaceListing','runner-project':'RunnerProject'}
for(const [file,type] of Object.entries(cases)) test(file,()=>{
 const validate=validator(`protocol#/definitions/${type}`)
 assert.ok(validate(JSON.parse(readFileSync(new URL(`./fixtures/${file}.json`,import.meta.url),'utf8'))),JSON.stringify(validate.errors))
})
test('an interrupted model response resets the draft within the same three attempts', () => {
 const validate = validator('protocol#/definitions/StreamEvent')
 const event = JSON.parse(readFileSync(new URL('./fixtures/model-response-interrupted.json', import.meta.url), 'utf8'))
 assert.ok(validate(event), JSON.stringify(validate.errors))
 for (const change of [{ resetOutput: false }, { nextAttempt: 4 }, { maxAttempts: 4 }])
  assert.equal(validate({ ...event, payload: { ...event.payload, ...change } }), false)
})
test('Runner progress accepts a single tool event or a bounded batch', () => {
 const validate = validator('protocol#/definitions/RunnerProgress')
 const batch = JSON.parse(readFileSync(new URL('./fixtures/runner-progress.json', import.meta.url), 'utf8'))
 const first = batch.events[0]
 assert.ok(validate(batch))
 assert.ok(validate(first))
 assert.equal(validate({ events: [] }), false)
 assert.equal(validate({ events: Array(129).fill(first) }), false)
 assert.equal(validate({ events: [{ ...first, type: 'agent_end' }] }), false)
})
test('the personal chat view includes replies while hiding callback inputs', () => {
 const validate = validator('protocol#/definitions/PersonalChatPage')
 const page = JSON.parse(readFileSync(new URL('./fixtures/personal-chat.json', import.meta.url), 'utf8'))
 assert.ok(validate(page), JSON.stringify(validate.errors))
 for (const extra of [{text: 'internal'}, {files: page.messages[0].files}, {images: page.messages[1].answerImages}, {replyTo: {}}])
  assert.equal(validate({ ...page, messages: [{ ...page.messages[1], ...extra }] }), false)
})
test('live chat events only expose text deltas and lifecycle markers', () => {
 const validate = validator('protocol#/definitions/ChatEvent')
 const update = JSON.parse(readFileSync(new URL('./fixtures/chat-event.json', import.meta.url), 'utf8'))
 assert.ok(validate(update))
 assert.ok(validate({runId: 'run_123', type: 'model_retry'}))
 for (const type of ['message_reasoning_update', 'tool_execution_start', 'message_end'])
  assert.equal(validate({ ...update, type }), false)
 assert.equal(validate({ ...update, payload: {delta: 'ok', message: {}} }), false)
})
test('uploads accept data or a session file ID and stored files omit bytes', () => {
 const valid = validator('protocol#/definitions/UserMessage')
 const upload = {name: 'notes.txt', mediaType: 'text/plain', url: 'data:text/plain;base64,QQ=='}
 const ref = {id: 'a'.repeat(64)}
 assert.ok(valid({role: 'user', files: [upload, ref]}))
 for (const files of [[], [{...upload, url: 'https://example.test'}], [ref, ref, ref, ref, ref], [{...upload, ...ref}]])
  assert.equal(valid({role: 'user', files}), false)
 const stored = validator('protocol#/definitions/FileAttachment')
 assert.ok(stored({...ref, name: upload.name, mediaType: upload.mediaType, size: 1}))
 assert.equal(stored({...ref, ...upload, size: 1}), false)
})
test('mixed roles are rejected',()=>{
 const validate=validator('protocol#/definitions/ChatRequest')
 assert.equal(validate({sessionId:'s',messages:[{role:'user',content:'hi'},{role:'tool',toolCallId:'c',status:'SUCCEEDED',content:'ok'}]}),false)
})
test('public submissions reject tool results, tool metadata and multiple user messages',()=>{
 const validate=validator('protocol#/definitions/ChatSubmission')
 const user={sessionId:'s',messages:[{role:'user',content:'hi'}]}
 assert.ok(validate(user))
 assert.equal(validate({...user,clientTools:[]}),false)
 assert.equal(validate({...user,clientInstructions:'local instructions'}),false)
 assert.equal(validate({...user,messages:[{role:'tool',toolCallId:'c',status:'SUCCEEDED',content:'ok'}]}),false)
 assert.equal(validate({...user,messages:[...user.messages,...user.messages]}),false)
})
test('public and Runner endpoints use distinct request contracts',()=>{
 const api=JSON.parse(readFileSync(new URL('./openapi.json',import.meta.url),'utf8'))
 assert.equal(api.paths['/chat'].post.requestBody.content['application/json'].schema.$ref,'schema.json#/definitions/ChatSubmission')
 assert.equal(api.paths['/device/chat'].post.requestBody.content['application/json'].schema.$ref,'schema.json#/definitions/ChatRequest')
 const validate=validator('protocol#/definitions/ChatRequest')
 assert.equal(validate({sessionId:'s',messages:[{role:'user',content:'hi'}]}),false)
 assert.ok(validate({sessionId:'s',runId:'r',messages:[{role:'tool',toolCallId:'c',status:'SUCCEEDED',content:'ok'}]}))
})
test('runners and jobs do not require a workspace',()=>{
 const runner=JSON.parse(readFileSync(new URL('./fixtures/runner-registration.json',import.meta.url),'utf8'))
 runner.workspaces=false
 const validateRunner=validator('protocol#/definitions/RunnerInfo')
 assert.ok(validateRunner(runner),JSON.stringify(validateRunner.errors))
 const poll=JSON.parse(readFileSync(new URL('./fixtures/runner-poll.json',import.meta.url),'utf8'))
 delete poll.job.workspace
 const validatePoll=validator('protocol#/definitions/RunnerPoll')
 assert.ok(validatePoll(poll),JSON.stringify(validatePoll.errors))
 poll.job.workspace=null
 assert.ok(validatePoll(poll),JSON.stringify(validatePoll.errors))
})

test('a project may disable every client tool',()=>{
 const project=JSON.parse(readFileSync(new URL('./fixtures/runner-project.json',import.meta.url),'utf8'))
 project.enabledTools=[]
 const validate=validator('protocol#/definitions/RunnerProject')
 assert.ok(validate(project),JSON.stringify(validate.errors))
})

test('runner build metadata is optional and supports mixed versions',()=>{
 const runner=JSON.parse(readFileSync(new URL('./fixtures/runner-registration.json',import.meta.url),'utf8'))
 const validate=validator('protocol#/definitions/RunnerInfo')
 assert.ok(validate(runner),JSON.stringify(validate.errors))
 for(const field of ['version','buildRevision','protocolVersion']) runner[field]=null
 assert.ok(validate(runner),JSON.stringify(validate.errors))
 for(const field of ['version','buildRevision','protocolVersion']) delete runner[field]
 assert.ok(validate(runner),JSON.stringify(validate.errors))
 runner.version='x'.repeat(129)
 assert.equal(validate(runner),false)
})

test('login pairing accepts known clients without a Runner descriptor', () => {
 const api = JSON.parse(readFileSync(new URL('./openapi.json', import.meta.url), 'utf8'))
 const validate = ajv.compile(api.paths['/pairings/start'].post.requestBody.content['application/json'].schema)
 for (const name of ['Web browser', 'JAgent Desktop', 'JAgent iOS'])
  assert.ok(validate({ purpose: 'LOGIN', name }), name)
 assert.equal(validate({ purpose: 'LOGIN', name: 'Unknown client' }), false)
 assert.equal(validate({ purpose: 'DEVICE', name: 'JAgent iOS' }), false)
})

test('phone QR carries an origin and a single-use login claim', () => {
 const api = JSON.parse(readFileSync(new URL('./openapi.json', import.meta.url), 'utf8'))
 for (const path of ['/pairings/phone', '/pairings/phone/cancel'])
  assert.deepEqual(api.paths[path].post.security, [{ browserSession: [] }])
 const valid = validator('protocol#/definitions/PhoneLoginQR')
 const qr = JSON.parse(readFileSync(new URL('./fixtures/phone-login.json', import.meta.url), 'utf8'))
 assert.ok(valid(qr))
 for (const origin of ['http://example.com', 'https://example.com/path', 'https://user@example.com'])
  assert.ok(!valid({ ...qr, origin }))
 assert.ok(!valid({ ...qr, claim: 'ABCD-2345' }))
 assert.ok(!valid({ ...qr, type: 'DEVICE' }))
})

test('only enrolled devices can execute jobs', () => {
 const api = JSON.parse(readFileSync(new URL('./openapi.json', import.meta.url), 'utf8'))
 for (const [path, methods] of Object.entries(api.paths)) {
  if (path.startsWith('/device/')) {
   for (const operation of Object.values(methods as Record<string, { security: object[] }>))
    assert.deepEqual(operation.security, [{ device: [] }], path)
  }
 }
 for (const action of ['info', 'approve', 'reject'])
  assert.deepEqual(api.paths['/pairings/' + action].post.security, [{ browserSession: [] }, { operator: [] }])
 for (const action of ['start', 'poll', 'finish'])
  assert.deepEqual(api.paths['/pairings/' + action].post.security, [])
 assert.deepEqual(api.paths['/admin/users'].post.security, [{ operator: [] }])
 for (const action of ['register', 'login']) assert.deepEqual(api.paths['/access/' + action].post.security, [])
 assert.deepEqual(api.paths['/access/password'].post.security, [{ browserSession: [] }])
 for (const [path, method] of [['/access/tokens', 'get'], ['/access/tokens/{id}', 'delete']]) {
  assert.deepEqual(Object.keys(api.paths[path]), [method])
  assert.deepEqual(api.paths[path][method].security, [{ browserSession: [] }])
 }
 const validate = validator('protocol#/definitions/RunnerInfo')
 const device = JSON.parse(readFileSync(new URL('./fixtures/runner-registration.json', import.meta.url), 'utf8'))
 assert.equal(validate({ ...device, tools: [] }), false)
 delete device.runnerType
 assert.equal(validate(device), false)
})

test('Runner skill archives have a SHA-256 digest and a device-only download', () => {
 const validate = validator('protocol#/definitions/ChatResponse')
 const action = JSON.parse(readFileSync(new URL('./fixtures/requires-action.json', import.meta.url), 'utf8'))
 assert.ok(validate({ ...action, skillArchiveSha256: 'a'.repeat(64) }))
 assert.equal(validate({ ...action, skillArchiveSha256: 'invalid' }), false)
 const api = JSON.parse(readFileSync(new URL('./openapi.json', import.meta.url), 'utf8'))
 const get = api.paths['/device/runs/{run}/skills'].get
 assert.deepEqual(get.security, [{ device: [] }])
 assert.equal(get.responses[200].content['application/zip'].schema.format, 'binary')
})

test('personal Agent switches cannot change the deployment Evolution policy', () => {
 const valid = validator('protocol#/definitions/AgentSwitch')
 for (const agent of ['review', 'dream', 'recovery']) assert.ok(valid({agent, enabled:false}))
 assert.equal(valid({agent:'evolution', enabled:true}), false)
 assert.equal(valid({agent:'review'}), false)
})

test('Evolution requires a browser session and validates issue decisions', () => {
 const api = JSON.parse(readFileSync(new URL('./openapi.json', import.meta.url), 'utf8'))
 for (const path of ['/evolution', '/evolution/issues/{id}'])
  for (const method of ['get', 'post'])
   assert.deepEqual(api.paths[path][method].security, [{ browserSession: [] }])
 const thread = JSON.parse(readFileSync(new URL('./fixtures/evolution-thread.json', import.meta.url), 'utf8'))
 const valid = validator('protocol#/definitions/EvolutionThread')
 assert.ok(valid(thread))
 assert.equal(valid({ ...thread, issue: { ...thread.issue, state: 'FIXED' } }), false)
 const board = validator('protocol#/definitions/EvolutionBoard')
 const overview = { enabled: true, proactive: false, retryAt: 0, running: false, issues: [thread.issue], activity: thread.entries }
 const study = { ...thread.entries[0], issueId: '', kind: 'research', text: 'Compare file conversion checks.' }
 assert.equal(board(overview), false)
 assert.ok(board({ ...overview, research: [study] }))
 assert.equal(board({ ...overview, research: Array(61).fill(study) }), false)
 const configure = validator('protocol#/definitions/EvolutionAction')
 const enable = { action: 'configure', enabled: true }
 assert.ok(configure(enable))
 assert.equal(configure({ action: 'configure' }), false)
 assert.ok(configure({ ...enable, proactive: true }))
 assert.equal(configure({ ...enable, proactive: 'yes' }), false)
 assert.equal(configure({ ...enable, budget: 3 }), false)
 assert.equal(board({ ...overview, retryAt: -1, research: [] }), false)
 assert.equal(configure({ action: 'research', text: ' ' }), false)
 const update = validator('protocol#/definitions/EvolutionIssueAction')
 for (const action of ['comment', 'dismiss', 'verify']) {
  assert.ok(update({ action, text: 'The regression test now covers all three sheets.' }))
  assert.equal(update({ action }), false)
 }
 assert.ok(update({ action: 'critique' }))
 assert.equal(update({ action: 'deploy' }), false)
})

test('the guide and OpenAPI agree on device, contact, Evolution and sign-in operations', () => {
 const guide = readFileSync(new URL('./README.md', import.meta.url), 'utf8')
 const api = JSON.parse(readFileSync(new URL('./openapi.json', import.meta.url), 'utf8'))
 const documented = new Set<string>()
 const specified = new Set<string>()
 // Path parameter names can differ between examples and schemas.
 function record(operations: Set<string>, method: string, path: string) {
  if (/^\/(access|contacts|device|devices|evolution|pairings|personal\/agent-settings|source)(\/|$)/.test(path))
   operations.add(method.toUpperCase() + ' ' + path.replace(/\{[^}]+\}/g, '{}'))
 }
 for (const [path, operations] of Object.entries(api.paths))
  for (const method of Object.keys(operations as object))
   if (/^(get|post|put|delete|patch)$/.test(method)) record(specified, method, path)
 for (const [, method, path] of guide.matchAll(/`(GET|POST|PUT|DELETE|PATCH) (?:\/api\/v1)?(\/[^`?\s]+)/g))
  record(documented, method, path)
 assert.deepEqual(documented, specified)
})
