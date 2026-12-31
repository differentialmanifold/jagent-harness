
<template>
  <main class="contacts">
    <section>
      <header>
        <h2>Contacts</h2>
        <el-button :loading="busy" @click="refresh">Refresh</el-button>
      </header>
      <p>Exchange account IDs with someone on this Harness. Once you both add each other, your JAgents can exchange text messages.</p>
      <p>Your account ID <code>{{ directory.userId }}</code></p>
      <form @submit.prevent="add">
        <el-input v-model.trim="peer" placeholder="Their account ID" aria-label="Their account ID" />
        <el-input v-model.trim="label" placeholder="Private label" aria-label="Private label" maxlength="64" />
        <el-button type="primary" native-type="submit" :disabled="busy || !peer || !label">Add contact</el-button>
      </form>
      <p v-if="error" role="alert">{{ error }}</p>
      <article v-for="entry in directory.contacts" :key="entry.userId">
        <header>
          <strong>{{ entry.label }}</strong>
          <el-tag v-if="!entry.connected" type="info">Waiting for them to add you</el-tag>
          <el-button v-else :disabled="busy" @click="open(entry.userId)">{{ selected === entry.userId ? 'Close' : 'Messages' }}</el-button>
          <el-button text :disabled="busy" @click="remove(entry.userId)">Remove</el-button>
        </header>
        <code>{{ entry.userId }}</code>
        <div v-if="entry.connected && selected === entry.userId" class="thread">
          <p>In Chat, ask JAgent to read messages from {{ entry.label }} or send them a message. Incoming messages never start work automatically.</p>
          <p v-if="!messages.length">No messages yet.</p>
          <div v-for="(message, index) in messages" :key="index" class="message-body">
            <strong>{{ message.senderId === directory.userId ? 'You' : entry.label }}</strong>
            <small>{{ new Date(message.createdAt).toLocaleString() }}</small>
            <p>{{ message.text }}</p>
          </div>
        </div>
      </article>
    </section>
  </main>
</template>

<script setup lang="ts">
import { onMounted, ref } from 'vue'
import { request, errorText } from '../api/http.ts'

interface Contact { userId: string; label: string; connected: boolean }
interface Message { senderId: string; text: string; createdAt: number }

const directory = ref<{ userId: string; contacts: Contact[] }>({ userId: '', contacts: [] })
const peer = ref(''), label = ref(''), error = ref(''), selected = ref('')
const busy = ref(false), messages = ref<Message[]>([])
const base = '/api/v1/contacts'
const path = (id: string) => base + '/' + encodeURIComponent(id)

async function load(change?: () => Promise<void>) {
  busy.value = true
  error.value = ''
  try {
    await change?.()
    directory.value = await request(base)
    if (!directory.value.contacts.some(c => c.connected && c.userId === selected.value)) selected.value = ''
    messages.value = selected.value ? await request(path(selected.value) + '/messages') : []
  } catch (e) {
    error.value = errorText(e)
  } finally {
    busy.value = false
  }
}
function refresh() { return load() }
function add() {
  return load(async () => {
    await request(path(peer.value), { method: 'PUT', body: JSON.stringify({ label: label.value }) })
    peer.value = label.value = ''
  })
}
function remove(id: string) {
  return load(async () => { await request(path(id), { method: 'DELETE' }) })
}
function open(id: string) {
  selected.value = selected.value === id ? '' : id
  messages.value = []
  return load()
}
onMounted(refresh)
</script>

<style scoped>
.contacts { background: var(--el-bg-color); overflow: auto; padding: 24px; overflow-wrap: anywhere; }
section { margin: auto; max-width: 820px; }
header, form { display: flex; gap: 12px; align-items: center; }
h2, header strong { margin: 0 auto 0 0; }
form { margin: 24px 0; }
p, code, small { font-size: 14px; line-height: 1.6; color: var(--el-text-color-regular); }
article, .message-body { border-top: 1px solid var(--el-border-color); padding: 16px 0; }
.thread { background: var(--el-fill-color-lighter); margin-top: 12px; padding: 2px 16px; }
.message-body p { white-space: pre-wrap; margin-bottom: 0; }
small { font-size: 12px; margin-left: 12px; }
[role="alert"] { color: var(--el-color-danger); }
@media (max-width: 650px) {
  header, form { flex-wrap: wrap; }
  .contacts { padding: 16px; }
}
</style>
