<template>
  <div class="fm-settings-panel">
    <div class="fm-setting-item">
      <label class="fm-setting-label">{{ $t("Root Directory") }}</label>
      <Input v-model:value="form.root_dir" placeholder="/var/www" />
      <div class="fm-setting-help">
        {{ $t("The base directory (sandbox) accessible by the File Manager.") }}
      </div>
    </div>

    <div class="fm-setting-item">
      <Checkbox v-model:checked="form.allowed_edit">
        {{ $t("Allow Edit & Delete") }}
      </Checkbox>
      <div class="fm-setting-help">
        {{ $t("Allow users to modify, create, or delete files and folders.") }}
      </div>
    </div>

    <Button type="primary" :loading="saving" @click="handleSave">
      {{ $t("Save") }}
    </Button>
  </div>
</template>

<script setup lang="ts">
import { useShared } from "@nginxui/plugin-sdk";

const props = defineProps<{
  settings: Record<string, any>;
  save: (newSettings: Record<string, any>) => Promise<void>;
}>();

const { Input, Checkbox, Button, message } = window.NginxUI.shared.antdvNext;
const { reactive, ref, watch } = window.NginxUI.shared.vue;

const shared = useShared();
const $t = (msgid: string) => (shared.gettext as any).$gettext(msgid);

const saving = ref(false);
const form = reactive({
  root_dir: props.settings?.root_dir || "/var/www",
  allowed_edit: props.settings?.allowed_edit ?? true,
});

watch(
  () => props.settings,
  (val) => {
    if (val) {
      form.root_dir = val.root_dir || "/var/www";
      form.allowed_edit = val.allowed_edit ?? true;
    }
  },
  { deep: true },
);

async function handleSave() {
  saving.value = true;
  const payload = {
    root_dir: form.root_dir.trim() || "/var/www",
    allowed_edit: form.allowed_edit,
  };
  try {
    await props.save(payload);
    await shared.http.post("/plugins/io.github.aurakomputer.filemanager/http/config", payload);
    message?.success($t("Settings saved successfully"));
  } catch (err: any) {
    message?.error(err?.message || $t("Failed to save settings"));
  } finally {
    saving.value = false;
  }
}
</script>

<style scoped>
.fm-settings-panel {
  max-width: 560px;
}
.fm-setting-item {
  margin-bottom: 16px;
}
.fm-setting-label {
  display: block;
  margin-bottom: 6px;
  font-weight: 500;
}
.fm-setting-help {
  margin-top: 4px;
  font-size: 12px;
  color: var(--ant-color-text-secondary);
}
</style>
