<template>
  <form @submit.prevent="save">
    <label>Username
      <el-input v-model="username" aria-label="Username" autocomplete="username" :readonly="!!user?.username" required maxlength="48" />
      <small v-if="!user">Use 3–48 letters (a–z), numbers, dots, hyphens or underscores. Start with a letter or number.</small>
    </label>
    <label v-if="user?.hasPassword">Current password
      <el-input v-model="currentPassword" type="password" autocomplete="current-password" required />
    </label>
    <label>{{ user ? 'New password' : 'Password' }}
      <el-input v-model="password" type="password" autocomplete="new-password" required placeholder="15–256 characters" />
    </label>
    <label>Confirm password
      <el-input v-model="confirm" type="password" autocomplete="new-password" required />
    </label>
    <p v-if="user">Saving a password signs out your other sessions and revokes access for all external assistants.</p>
    <el-alert v-if="error" type="error" :closable="false" :title="error" />
    <el-button type="primary" native-type="submit" :loading="busy">{{ user ? 'Save password' : 'Create account' }}</el-button>
    <el-button v-if="!user" text :disabled="busy" @click="emit('cancel')">Back to sign in</el-button>
  </form>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { post, type Account } from '../api/access.ts'
import { errorText } from '../api/http.ts'

const props = defineProps<{ user?: Account }>()
const emit = defineEmits(['saved', 'cancel'])
const username = ref(props.user?.username ?? ''), currentPassword = ref(''), password = ref(''), confirm = ref('')
const busy = ref(false), error = ref('')
async function save() {
  if (busy.value) return
  if (password.value !== confirm.value) { error.value = 'Passwords do not match.'; return }
  busy.value = true
  try {
    const body = { username: username.value, password: password.value }
    if (props.user?.hasPassword) await post('access/password', { ...body, currentPassword: currentPassword.value })
    else await post(props.user ? 'access/setup' : 'access/register', body)
    emit('saved')
  } catch (e) { error.value = errorText(e) } finally { busy.value = false }
}
</script>

<style scoped>
form { display: grid; gap: 14px; }
label { display: grid; gap: 6px; font-size: 14px; }
.el-button + .el-button { margin-left: 0; }
small, p { margin: 0; font-size: 13px; color: var(--el-text-color-secondary); }
</style>
