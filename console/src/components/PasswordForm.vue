<template>
  <form @submit.prevent="save">
    <label>Username
      <el-input v-model="username" autocomplete="username" :readonly="!!user.username" required maxlength="48" />
    </label>
    <label v-if="user.hasPassword">Current password
      <el-input v-model="currentPassword" type="password" autocomplete="current-password" required />
    </label>
    <label>New password
      <el-input v-model="password" type="password" autocomplete="new-password" required placeholder="15–256 characters" />
    </label>
    <label>Confirm password
      <el-input v-model="confirm" type="password" autocomplete="new-password" required />
    </label>
    <p>Saving a password signs out your other sessions.</p>
    <el-alert v-if="error" type="error" :closable="false" :title="error" />
    <el-button type="primary" native-type="submit" :loading="busy">Save password</el-button>
  </form>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { post, type Account } from '../api/access.ts'
import { errorText } from '../api/http.ts'

const props = defineProps<{ user: Account }>()
const emit = defineEmits(['saved'])
const username = ref(props.user.username ?? ''), currentPassword = ref(''), password = ref(''), confirm = ref('')
const busy = ref(false), error = ref('')
async function save() {
  if (password.value !== confirm.value) { error.value = 'Passwords do not match.'; return }
  busy.value = true
  try {
    await post(props.user.hasPassword ? 'access/password' : 'access/setup', {
      username: username.value, password: password.value, currentPassword: currentPassword.value
    })
    emit('saved')
  } catch (e) { error.value = errorText(e) } finally { busy.value = false }
}
</script>

<style scoped>
form { display: grid; gap: 14px; }
label { display: grid; gap: 6px; font-size: 14px; }
p { margin: 0; font-size: 13px; color: #64748b; }
</style>
