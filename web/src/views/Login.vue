<template>
  <div class="login">
    <div class="box">
      <Logo :size="52" class="login-logo" />
      <h1>Junction</h1>
      <p class="muted">代理管理服务 · 仅限局域网访问</p>
      <el-alert v-if="desktop" type="info" :closable="false" show-icon title="桌面版不用密码" description="请从菜单栏的 Junction 图标重新打开窗口。" style="margin-bottom: 14px" />
      <el-form v-else @submit.prevent="submit">
        <el-form-item :error="error">
          <el-input v-model="password" type="password" show-password size="large" placeholder="管理密码" autofocus :prefix-icon="Lock" />
        </el-form-item>
        <el-button type="primary" size="large" native-type="submit" :loading="loading" style="width: 100%">登录</el-button>
      </el-form>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { Lock } from '@element-plus/icons-vue'
import { ApiError, isDesktop, login } from '../api/server'
import Logo from '../components/Logo.vue'

const desktop = isDesktop()
const password = ref('')
const error = ref('')
const loading = ref(false)
const router = useRouter()
const route = useRoute()

async function submit() {
  error.value = ''
  loading.value = true
  try {
    await login(password.value)
    router.replace((route.query.redirect as string) || '/rules')
  } catch (e) {
    error.value = e instanceof ApiError ? e.message : String(e)
  } finally {
    loading.value = false
  }
}
</script>

<style scoped>
.login {
  height: 100%;
  display: grid;
  place-items: center;
  background: radial-gradient(circle at 30% 20%, rgba(251, 146, 60, 0.14), transparent 50%), radial-gradient(circle at 80% 80%, rgba(194, 65, 12, 0.08), transparent 50%), var(--app-bg);
}
.box {
  width: 340px;
  padding: 36px 30px 24px;
  background: var(--card-bg);
  border: 1px solid var(--border);
  border-radius: 12px;
  text-align: center;
  box-shadow: 0 10px 40px rgba(0, 0, 0, 0.06);
}
.login-logo {
  margin: 0 auto;
  filter: drop-shadow(0 6px 14px rgba(234, 88, 12, 0.35));
}
h1 {
  margin: 14px 0 4px;
  font-size: 22px;
}
.box > p {
  margin: 0 0 22px;
  font-size: 13px;
}
</style>
