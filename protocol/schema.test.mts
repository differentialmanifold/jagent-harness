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
const cases={'user-request':'ChatSubmission','runner-request':'ChatRequest','tool-results':'ChatRequest','requires-action':'ChatResponse','completed':'ChatResponse','stream-event':'StreamEvent','runner-registration':'RunnerInfo','runner-poll':'RunnerPoll','runner-workspace-listing':'WorkspaceListing','runner-project':'RunnerProject'}
for(const [file,type] of Object.entries(cases)) test(file,()=>{
 const validate=validator(`protocol#/definitions/${type}`)
 assert.ok(validate(JSON.parse(readFileSync(new URL(`./fixtures/${file}.json`,import.meta.url),'utf8'))),JSON.stringify(validate.errors))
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
 assert.deepEqual(api.paths['/access/password'].post.security, [{ browserSession: [] }])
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
