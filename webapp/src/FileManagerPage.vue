<template>
  <div class="fm-container">
    <!-- Top Bar: Breadcrumb + Search -->
    <div class="fm-header">
      <Breadcrumb class="fm-breadcrumb">
        <BreadcrumbItem @click="goTo('/')">(root)</BreadcrumbItem>
        <BreadcrumbItem v-for="(seg, i) in pathSegments" :key="i" @click="goTo(seg.path)">
          {{ seg.name }}
        </BreadcrumbItem>
      </Breadcrumb>

      <div class="fm-search-box">
        <Input
          v-model:value="searchQuery"
          :placeholder="
            isRecursiveSearch ? $t('Search all subdirectories...') : $t('Filter current folder...')
          "
          allowClear
          size="small"
          style="width: 240px"
          @pressEnter="handleSearchSubmit"
          @change="handleSearchInput"
        >
          <template #prefix><SearchOutlined /></template>
        </Input>
        <Checkbox v-model:checked="isRecursiveSearch" @change="handleSearchSubmit">
          {{ $t("Recursive") }}
        </Checkbox>
      </div>
    </div>

    <!-- Toolbar -->
    <div class="fm-toolbar">
      <Button type="primary" :disabled="!allowedEdit" @click="openCreateModal(false)">
        <template #icon><FileAddOutlined /></template>
        {{ $t("New File") }}
      </Button>

      <Button :disabled="!allowedEdit" @click="openCreateModal(true)">
        <template #icon><FolderAddOutlined /></template>
        {{ $t("New Folder") }}
      </Button>

      <Upload :customRequest="handleUpload" :showUploadList="false" :disabled="!allowedEdit">
        <Button :disabled="!allowedEdit">
          <template #icon><UploadOutlined /></template>
          {{ $t("Upload File") }}
        </Button>
      </Upload>

      <Button :disabled="!allowedEdit" @click="urlModalOpen = true">
        <template #icon><CloudDownloadOutlined /></template>
        {{ $t("Upload from URL") }}
      </Button>

      <!-- Bulk Actions when rows are selected -->
      <template v-if="selectedRowKeys.length > 0">
        <Button :disabled="!allowedEdit" @click="setBulkClipboard('copy')">
          <template #icon><CopyOutlined /></template>
          {{ $t("Copy Selected") }} ({{ selectedRowKeys.length }})
        </Button>
        <Button :disabled="!allowedEdit" @click="setBulkClipboard('move')">
          <template #icon><ScissorOutlined /></template>
          {{ $t("Move Selected") }} ({{ selectedRowKeys.length }})
        </Button>
        <Button :disabled="!allowedEdit" @click="openZipModal(selectedPaths)">
          <template #icon><FileZipOutlined /></template>
          {{ $t("Compress ZIP") }} ({{ selectedRowKeys.length }})
        </Button>
        <Button danger :disabled="!allowedEdit" @click="handleBulkDelete">
          <template #icon><DeleteOutlined /></template>
          {{ $t("Delete Selected") }} ({{ selectedRowKeys.length }})
        </Button>
      </template>

      <!-- Paste button if clipboard has items -->
      <Button v-if="clipboard" type="dashed" :disabled="!allowedEdit" @click="handlePaste">
        <template #icon><SnippetsOutlined /></template>
        {{
          clipboard.mode === "copy"
            ? `${$t("Paste Copy")} (${clipboard.items.length})`
            : `${$t("Move Here")} (${clipboard.items.length})`
        }}
      </Button>
      <Button v-if="clipboard" size="small" @click="clipboard = null">
        {{ $t("Cancel") }}
      </Button>

      <Button @click="loadFiles">
        <template #icon><ReloadOutlined /></template>
        {{ $t("Refresh") }}
      </Button>
    </div>

    <!-- File Table -->
    <Table
      :dataSource="displayedFiles"
      :columns="columns"
      :rowKey="(record: FileEntry) => record.path || record.name"
      :rowSelection="rowSelection"
      :pagination="false"
      size="small"
      :loading="loading"
      class="fm-table"
    >
      <template #bodyCell="{ column, record }">
        <template v-if="column.key === 'name'">
          <span
            :class="['fm-entry', record.is_dir ? 'fm-folder' : 'fm-file']"
            @click="handleEntryClick(record)"
          >
            <FolderOutlined v-if="record.is_dir" class="fm-icon" />
            <FileOutlined v-else class="fm-icon" />
            <span>{{ record.name }}</span>
            <span v-if="isRecursiveMode && record.path" class="fm-subpath">
              ({{ record.path }})
            </span>
          </span>
        </template>

        <template v-if="column.key === 'size'">
          {{ record.is_dir ? "-" : formatBytes(record.size) }}
        </template>

        <template v-if="column.key === 'mode'">
          <Tag class="fm-mode-tag" @click="allowedEdit ? openChmodModal(record) : null">
            {{ record.mode || "-" }}
          </Tag>
        </template>

        <template v-if="column.key === 'action'">
          <div class="fm-actions">
            <Button
              v-if="!record.is_dir && isPreviewableMedia(record.name)"
              size="small"
              @click="openMediaPreview(record)"
            >
              {{ $t("Preview") }}
            </Button>
            <Button v-else-if="!record.is_dir" size="small" @click="openEditor(record)">
              {{ $t("Edit") }}
            </Button>

            <Dropdown
              :menu="{
                items: getActionMenuItems(record),
                onClick: ({ key }: { key: string }) => handleMenuClick(key, record),
              }"
              :trigger="['click']"
              placement="bottomRight"
            >
              <Button size="small" @click.prevent>
                <MoreOutlined />
              </Button>
            </Dropdown>
          </div>
        </template>
      </template>
    </Table>

    <div v-if="hasLoadError" class="fm-error">
      {{ $t("Failed to load file list. Please check plugin logs.") }}
    </div>

    <!-- Modal 1: Create File / Folder -->
    <Modal
      v-model:open="createModalOpen"
      :title="createIsDir ? $t('New Folder') : $t('New File')"
      :okText="$t('Create')"
      :cancelText="$t('Cancel')"
      @ok="submitCreate"
    >
      <Input
        v-model:value="newItemName"
        :placeholder="createIsDir ? 'new-folder' : 'index.html'"
        @pressEnter="submitCreate"
      />
    </Modal>

    <!-- Modal 2: Upload from URL -->
    <Modal
      v-model:open="urlModalOpen"
      :title="$t('Upload File from URL')"
      :confirmLoading="urlUploading"
      :okText="$t('Download')"
      :cancelText="$t('Cancel')"
      @ok="submitUploadUrl"
    >
      <div class="fm-form-group">
        <label>{{ $t("File URL") }}:</label>
        <Input v-model:value="remoteUrl" placeholder="https://example.com/archive.zip" />
      </div>
      <div class="fm-form-group">
        <label>{{ $t("Filename (Optional)") }}:</label>
        <Input
          v-model:value="remoteFilename"
          :placeholder="$t('Auto-detected from URL if empty')"
        />
      </div>
    </Modal>

    <!-- Modal 3: Rename -->
    <Modal
      v-model:open="renameModalOpen"
      :title="$t('Rename')"
      :okText="$t('Save')"
      :cancelText="$t('Cancel')"
      @ok="submitRename"
    >
      <Input v-model:value="renameNewName" @pressEnter="submitRename" />
    </Modal>

    <!-- Modal 4: Change Permissions (chmod) -->
    <Modal
      v-model:open="chmodModalOpen"
      :title="`${$t('Permissions')}: ${chmodTarget?.name || ''}`"
      :okText="$t('Apply')"
      :cancelText="$t('Cancel')"
      @ok="submitChmod"
    >
      <div class="fm-form-group">
        <label>{{ $t("Octal Mode (e.g. 0644, 0755)") }}:</label>
        <Input v-model:value="chmodMode" placeholder="0644" @pressEnter="submitChmod" />
      </div>
      <Checkbox v-if="chmodTarget?.is_dir" v-model:checked="chmodRecursive">
        {{ $t("Apply recursively to subdirectories and files") }}
      </Checkbox>
    </Modal>

    <!-- Modal 5: Compress to ZIP -->
    <Modal
      v-model:open="zipModalOpen"
      :title="$t('Compress to ZIP')"
      :confirmLoading="zipping"
      :okText="$t('Compress')"
      :cancelText="$t('Cancel')"
      @ok="submitZip"
    >
      <div class="fm-form-group">
        <label>{{ $t("Archive Filename") }}:</label>
        <Input v-model:value="zipArchiveName" placeholder="archive.zip" @pressEnter="submitZip" />
      </div>
    </Modal>

    <!-- Modal 6: Media & PDF Preview -->
    <Modal
      v-model:open="previewModalOpen"
      :title="previewTitle"
      width="75%"
      :footer="null"
      @cancel="closeMediaPreview"
    >
      <div class="fm-preview-box">
        <img v-if="previewType === 'image'" :src="previewBlobUrl" class="fm-preview-img" />
        <iframe
          v-else-if="previewType === 'pdf'"
          :src="previewBlobUrl"
          class="fm-preview-pdf"
        ></iframe>
      </div>
    </Modal>

    <!-- Modal 7: CodeMirror Editor -->
    <Modal
      v-model:open="editorModalOpen"
      :title="`${$t('Edit')}: ${editingFilePath}${isEditorDirty ? ' *' : ''}`"
      width="80%"
      :confirmLoading="savingFile"
      :okButtonProps="{ disabled: !allowedEdit }"
      :okText="$t('Save')"
      :cancelText="$t('Close')"
      :maskClosable="!isEditorDirty"
      @ok="saveEditorContent"
      @cancel="requestCloseEditor"
    >
      <div class="fm-editor-hint">
        {{ $t("Tip: Press Ctrl+S (or Cmd+S) to save changes quickly.") }}
      </div>
      <div ref="editorContainer" class="fm-codemirror-wrapper"></div>
    </Modal>
  </div>
</template>

<script setup lang="ts">
import { EditorView, basicSetup } from "codemirror";
import { EditorState } from "@codemirror/state";
import { keymap } from "@codemirror/view";
import { javascript } from "@codemirror/lang-javascript";
import { json } from "@codemirror/lang-json";
import { html } from "@codemirror/lang-html";
import { css } from "@codemirror/lang-css";
import { StreamLanguage } from "@codemirror/language";
import { nginx } from "@codemirror/legacy-modes/mode/nginx";
import { shell } from "@codemirror/legacy-modes/mode/shell";
import { yaml } from "@codemirror/legacy-modes/mode/yaml";
import { xml } from "@codemirror/legacy-modes/mode/xml";
import { sql } from "@codemirror/legacy-modes/mode/sql";
import { oneDark } from "@codemirror/theme-one-dark";
import { useShared } from "@nginxui/plugin-sdk";

const {
  Button,
  Table,
  Upload,
  Breadcrumb,
  BreadcrumbItem,
  Modal,
  Input,
  Dropdown,
  Checkbox,
  Tag,
  message,
} = window.NginxUI.shared.antdvNext;

const {
  FolderOutlined,
  FileOutlined,
  UploadOutlined,
  ReloadOutlined,
  FileAddOutlined,
  FolderAddOutlined,
  CloudDownloadOutlined,
  SnippetsOutlined,
  MoreOutlined,
  SearchOutlined,
  CopyOutlined,
  ScissorOutlined,
  DeleteOutlined,
  FileZipOutlined,
} = window.NginxUI.shared.antdvIcons;

const { computed, onMounted, ref, nextTick, onBeforeUnmount } = window.NginxUI.shared.vue;

interface FileEntry {
  name: string;
  path?: string;
  is_dir: boolean;
  size: number;
  mod_time: string;
  mode?: string;
}

interface FileListResponse {
  path: string;
  allowed_edit: boolean;
  items: FileEntry[];
}

interface GettextLike {
  $gettext: (msgid: string) => string;
}

const shared = useShared();
const http = shared.http;
const gettext = shared.gettext as GettextLike;
function $t(msgid: string): string {
  return gettext.$gettext(msgid);
}

const PLUGIN_ID = "io.github.aurakomputer.filemanager";
const API_BASE = `/plugins/${PLUGIN_ID}/http`;

const files = ref<FileEntry[]>([]);
const currentPath = ref("/");
const allowedEdit = ref(true);
const loading = ref(false);
const hasLoadError = ref(false);

// Search & Filter State
const searchQuery = ref("");
const isRecursiveSearch = ref(false);
const isRecursiveMode = ref(false);

// Multi-select State
const selectedRowKeys = ref<string[]>([]);

// Create File/Folder State
const createModalOpen = ref(false);
const createIsDir = ref(false);
const newItemName = ref("");

// Upload URL State
const urlModalOpen = ref(false);
const urlUploading = ref(false);
const remoteUrl = ref("");
const remoteFilename = ref("");

// Rename State
const renameModalOpen = ref(false);
const renameTarget = ref<FileEntry | null>(null);
const renameNewName = ref("");

// Chmod State
const chmodModalOpen = ref(false);
const chmodTarget = ref<FileEntry | null>(null);
const chmodMode = ref("0644");
const chmodRecursive = ref(false);

// Zip Compress State
const zipModalOpen = ref(false);
const zipping = ref(false);
const zipTargetPaths = ref<string[]>([]);
const zipArchiveName = ref("archive.zip");

// Media & PDF Preview State
const previewModalOpen = ref(false);
const previewTitle = ref("");
const previewType = ref<"image" | "pdf">("image");
const previewBlobUrl = ref("");

// Copy / Move Clipboard State (supports single & bulk)
const clipboard = ref<{
  mode: "copy" | "move";
  items: { sourcePath: string; name: string }[];
} | null>(null);

// CodeMirror Editor State
const editorModalOpen = ref(false);
const editingFilePath = ref("");
const savingFile = ref(false);
const isEditorDirty = ref(false);
const editorContainer = ref<HTMLElement | null>(null);
let editorView: EditorView | null = null;

const columns = computed(() => [
  { title: $t("Name"), dataIndex: "name", key: "name" },
  { title: $t("Size"), dataIndex: "size", key: "size", width: 110 },
  { title: $t("Permissions"), dataIndex: "mode", key: "mode", width: 110 },
  { title: $t("Modified"), dataIndex: "mod_time", key: "mod_time", width: 170 },
  { title: $t("Actions"), key: "action", width: 140 },
]);

const rowSelection = computed(() => ({
  selectedRowKeys: selectedRowKeys.value,
  onChange: (keys: string[]) => {
    selectedRowKeys.value = keys;
  },
}));

const selectedPaths = computed(() => selectedRowKeys.value);

const displayedFiles = computed(() => {
  if (isRecursiveMode.value || !searchQuery.value.trim()) {
    return files.value;
  }
  const q = searchQuery.value.toLowerCase();
  return files.value.filter((f) => f.name.toLowerCase().includes(q));
});

const pathSegments = computed(() => {
  if (currentPath.value === "/") return [];
  const parts = currentPath.value.split("/").filter(Boolean);
  return parts.map((name, i) => ({
    name,
    path: "/" + parts.slice(0, i + 1).join("/"),
  }));
});

function getRecordPath(record: FileEntry): string {
  return record.path || joinPath(currentPath.value, record.name);
}

function isArchiveFile(filename: string): boolean {
  const lower = filename.toLowerCase();
  return lower.endsWith(".zip") || lower.endsWith(".tar.gz") || lower.endsWith(".tgz");
}

function isPreviewableMedia(filename: string): boolean {
  const ext = filename.split(".").pop()?.toLowerCase() || "";
  return ["png", "jpg", "jpeg", "gif", "webp", "svg", "ico", "bmp", "pdf"].includes(ext);
}

function getActionMenuItems(record: FileEntry) {
  const items: any[] = [];

  if (!record.is_dir) {
    items.push({
      key: "download",
      label: $t("Download"),
    });
    if (isPreviewableMedia(record.name)) {
      items.push({
        key: "edit",
        label: $t("Edit as Text"),
      });
    }
  }

  if (!record.is_dir && isArchiveFile(record.name)) {
    items.push({
      key: "extract",
      label: $t("Extract Here"),
      disabled: !allowedEdit.value,
    });
  }

  items.push(
    {
      key: "zip",
      label: $t("Compress to ZIP"),
      disabled: !allowedEdit.value,
    },
    {
      key: "chmod",
      label: $t("Permissions (chmod)"),
      disabled: !allowedEdit.value,
    },
    {
      type: "divider" as const,
    },
    {
      key: "rename",
      label: $t("Rename"),
      disabled: !allowedEdit.value,
    },
    {
      key: "copy",
      label: $t("Copy"),
      disabled: !allowedEdit.value,
    },
    {
      key: "move",
      label: $t("Move"),
      disabled: !allowedEdit.value,
    },
    {
      key: "duplicate",
      label: $t("Duplicate"),
      disabled: !allowedEdit.value,
    },
    {
      type: "divider" as const,
    },
    {
      key: "delete",
      label: $t("Delete"),
      danger: true,
      disabled: !allowedEdit.value,
    },
  );

  return items;
}

function handleMenuClick(key: string, record: FileEntry) {
  switch (key) {
    case "download":
      handleDownload(record);
      break;
    case "edit":
      openEditor(record);
      break;
    case "extract":
      handleExtract(record);
      break;
    case "zip":
      openZipModal([getRecordPath(record)], `${record.name}.zip`);
      break;
    case "chmod":
      openChmodModal(record);
      break;
    case "rename":
      openRenameModal(record);
      break;
    case "copy":
      setClipboard("copy", record);
      break;
    case "move":
      setClipboard("move", record);
      break;
    case "duplicate":
      handleDuplicate(record);
      break;
    case "delete":
      handleDelete(record);
      break;
  }
}

function joinPath(base: string, name: string): string {
  return `${base.replace(/\/$/, "")}/${name}`;
}

function formatBytes(bytes: number): string {
  if (bytes === 0) return "0 B";
  const k = 1024;
  const sizes = ["B", "KB", "MB", "GB"];
  const i = Math.floor(Math.log(bytes) / Math.log(k));
  return `${parseFloat((bytes / Math.pow(k, i)).toFixed(1))} ${sizes[i]}`;
}

function getErrorMsg(err: any): string {
  return err?.response?.data?.error || err?.message || $t("An unexpected error occurred");
}

async function loadFiles() {
  loading.value = true;
  hasLoadError.value = false;
  isRecursiveMode.value = false;
  selectedRowKeys.value = [];
  try {
    const res = await http.get<FileListResponse>(`${API_BASE}/list`, {
      params: { path: currentPath.value },
    });

    files.value = res.items ?? [];
    if (typeof res.allowed_edit === "boolean") {
      allowedEdit.value = res.allowed_edit;
    }
  } catch (err) {
    hasLoadError.value = true;
    files.value = [];
    console.error("loadFiles failed:", err);
  } finally {
    loading.value = false;
  }
}

// SEARCH & FILTER
function handleSearchInput() {
  if (!searchQuery.value.trim() && isRecursiveMode.value) {
    loadFiles();
  }
}

async function handleSearchSubmit() {
  const q = searchQuery.value.trim();
  if (!q) {
    if (isRecursiveMode.value) await loadFiles();
    return;
  }
  if (!isRecursiveSearch.value) return;

  loading.value = true;
  isRecursiveMode.value = true;
  selectedRowKeys.value = [];
  try {
    const res = await http.get<{ items: FileEntry[] }>(`${API_BASE}/search`, {
      params: { path: currentPath.value, q },
    });
    files.value = res.items ?? [];
  } catch (err) {
    message?.error(getErrorMsg(err));
  } finally {
    loading.value = false;
  }
}

function handleEntryClick(record: FileEntry) {
  if (record.is_dir) {
    if (isRecursiveMode.value && record.path) {
      goTo(record.path);
    } else {
      enterDirectory(record.name);
    }
    return;
  }
  if (isPreviewableMedia(record.name)) {
    openMediaPreview(record);
  } else {
    openEditor(record);
  }
}

// 1. CREATE FILE / FOLDER
function openCreateModal(isDir: boolean) {
  createIsDir.value = isDir;
  newItemName.value = "";
  createModalOpen.value = true;
}

async function submitCreate() {
  if (!newItemName.value.trim()) return;
  try {
    await http.post(`${API_BASE}/create`, {
      path: joinPath(currentPath.value, newItemName.value.trim()),
      is_dir: createIsDir.value,
      content: "",
    });
    createModalOpen.value = false;
    message?.success($t("Created successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

// 2. EDIT FILE WITH CODEMIRROR
function detectLanguageExtension(filename: string) {
  const ext = filename.split(".").pop()?.toLowerCase();
  switch (ext) {
    case "js":
    case "ts":
    case "mjs":
    case "cjs":
      return javascript();
    case "json":
      return json();
    case "html":
    case "htm":
    case "vue":
      return html();
    case "css":
    case "scss":
    case "less":
      return css();
    case "conf":
    case "nginx":
      return StreamLanguage.define(nginx);
    case "sh":
    case "bash":
    case "zsh":
    case "env":
      return StreamLanguage.define(shell);
    case "yml":
    case "yaml":
      return StreamLanguage.define(yaml);
    case "xml":
    case "svg":
      return StreamLanguage.define(xml);
    case "sql":
      return StreamLanguage.define(sql);
    default:
      return [];
  }
}

async function openEditor(record: FileEntry) {
  const fullPath = getRecordPath(record);
  try {
    const res = await http.get<{ content: string }>(`${API_BASE}/read`, {
      params: { path: fullPath },
    });
    editingFilePath.value = fullPath;
    isEditorDirty.value = false;
    editorModalOpen.value = true;

    await nextTick();
    destroyEditor();

    if (editorContainer.value) {
      const saveShortcut = keymap.of([
        {
          key: "Mod-s",
          run: () => {
            if (allowedEdit.value && !savingFile.value) {
              saveEditorContent();
            }
            return true;
          },
        },
      ]);

      const updateListener = EditorView.updateListener.of((update) => {
        if (update.docChanged) {
          isEditorDirty.value = true;
        }
      });

      const startState = EditorState.create({
        doc: res.content ?? "",
        extensions: [
          basicSetup,
          oneDark,
          detectLanguageExtension(record.name),
          saveShortcut,
          updateListener,
          EditorState.readOnly.of(!allowedEdit.value),
        ],
      });
      editorView = new EditorView({
        state: startState,
        parent: editorContainer.value,
      });
    }
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

async function saveEditorContent() {
  if (!editorView) return;
  savingFile.value = true;
  try {
    const content = editorView.state.doc.toString();
    await http.post(`${API_BASE}/save`, {
      path: editingFilePath.value,
      content,
    });
    isEditorDirty.value = false;
    message?.success($t("File saved successfully"));
    editorModalOpen.value = false;
    destroyEditor();
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  } finally {
    savingFile.value = false;
  }
}

function requestCloseEditor() {
  if (isEditorDirty.value) {
    Modal.confirm({
      title: $t("Unsaved Changes"),
      content: $t("You have unsaved changes. Are you sure you want to close the editor?"),
      okText: $t("Discard Changes"),
      okType: "danger",
      cancelText: $t("Keep Editing"),
      onOk: () => {
        isEditorDirty.value = false;
        editorModalOpen.value = false;
        destroyEditor();
      },
    });
  } else {
    editorModalOpen.value = false;
    destroyEditor();
  }
}

function destroyEditor() {
  if (editorView) {
    editorView.destroy();
    editorView = null;
  }
}

// MEDIA & PDF PREVIEW
async function openMediaPreview(record: FileEntry) {
  const fullPath = getRecordPath(record);
  try {
    const res = await http.get(`${API_BASE}/download`, {
      params: { path: fullPath, inline: "1" },
      responseType: "blob",
    });
    const blob = res instanceof Blob ? res : new Blob([res as any]);
    closeMediaPreview();
    previewBlobUrl.value = URL.createObjectURL(blob);
    previewTitle.value = record.name;
    previewType.value = record.name.toLowerCase().endsWith(".pdf") ? "pdf" : "image";
    previewModalOpen.value = true;
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

function closeMediaPreview() {
  if (previewBlobUrl.value) {
    URL.revokeObjectURL(previewBlobUrl.value);
    previewBlobUrl.value = "";
  }
  previewModalOpen.value = false;
}

// DOWNLOAD FILE
async function handleDownload(record: FileEntry) {
  const fullPath = getRecordPath(record);
  try {
    const res = await http.get(`${API_BASE}/download`, {
      params: { path: fullPath },
      responseType: "blob",
    });
    const blob = res instanceof Blob ? res : new Blob([res as any]);
    const url = URL.createObjectURL(blob);
    const link = document.createElement("a");
    link.href = url;
    link.download = record.name;
    document.body.appendChild(link);
    link.click();
    link.remove();
    URL.revokeObjectURL(url);
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

// UPLOAD LOCAL
async function handleUpload({ file }: { file: File }) {
  try {
    const formData = new FormData();
    formData.append("file", file);
    formData.append("path", currentPath.value);
    await http.post(`${API_BASE}/upload`, formData);
    message?.success($t("File uploaded successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

// 3. UPLOAD FROM URL
async function submitUploadUrl() {
  if (!remoteUrl.value.trim()) return;
  urlUploading.value = true;
  try {
    await http.post(`${API_BASE}/upload-url`, {
      dir: currentPath.value,
      url: remoteUrl.value.trim(),
      filename: remoteFilename.value.trim(),
    });
    urlModalOpen.value = false;
    remoteUrl.value = "";
    remoteFilename.value = "";
    message?.success($t("File downloaded from URL successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  } finally {
    urlUploading.value = false;
  }
}

// 4. DUPLICATE
async function handleDuplicate(record: FileEntry) {
  try {
    await http.post(`${API_BASE}/duplicate`, {
      path: getRecordPath(record),
    });
    message?.success($t("Duplicated successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

// 5. RENAME
function openRenameModal(record: FileEntry) {
  renameTarget.value = record;
  renameNewName.value = record.name;
  renameModalOpen.value = true;
}

async function submitRename() {
  if (!renameTarget.value || !renameNewName.value.trim()) return;
  const oldPath = getRecordPath(renameTarget.value);
  const parentDir = oldPath.substring(0, oldPath.lastIndexOf("/")) || "/";
  const newPath = joinPath(parentDir, renameNewName.value.trim());
  try {
    await http.post(`${API_BASE}/move`, {
      source: oldPath,
      destination: newPath,
    });
    renameModalOpen.value = false;
    message?.success($t("Renamed successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

// CHMOD
function openChmodModal(record: FileEntry) {
  chmodTarget.value = record;
  chmodMode.value = record.mode || (record.is_dir ? "0755" : "0644");
  chmodRecursive.value = false;
  chmodModalOpen.value = true;
}

async function submitChmod() {
  if (!chmodTarget.value || !chmodMode.value.trim()) return;
  try {
    await http.post(`${API_BASE}/chmod`, {
      path: getRecordPath(chmodTarget.value),
      mode: chmodMode.value.trim(),
      recursive: chmodRecursive.value,
    });
    chmodModalOpen.value = false;
    message?.success($t("Permissions updated successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

// ARCHIVE: ZIP & EXTRACT
function openZipModal(paths: string[], defaultName = "archive.zip") {
  zipTargetPaths.value = paths;
  zipArchiveName.value = defaultName;
  zipModalOpen.value = true;
}

async function submitZip() {
  if (!zipArchiveName.value.trim() || zipTargetPaths.value.length === 0) return;
  zipping.value = true;
  try {
    let name = zipArchiveName.value.trim();
    if (!name.toLowerCase().endsWith(".zip")) name += ".zip";
    await http.post(`${API_BASE}/zip`, {
      paths: zipTargetPaths.value,
      destination: joinPath(currentPath.value, name),
    });
    zipModalOpen.value = false;
    selectedRowKeys.value = [];
    message?.success($t("Archive created successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  } finally {
    zipping.value = false;
  }
}

async function handleExtract(record: FileEntry) {
  try {
    await http.post(`${API_BASE}/extract`, {
      path: getRecordPath(record),
      dir: currentPath.value,
    });
    message?.success($t("Extracted successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

// 6 & 7. MOVE & COPY (Single & Bulk via Clipboard)
function setClipboard(mode: "copy" | "move", record: FileEntry) {
  clipboard.value = {
    mode,
    items: [{ sourcePath: getRecordPath(record), name: record.name }],
  };
  message?.info(
    mode === "copy"
      ? $t("Navigate to destination folder and click Paste Copy")
      : $t("Navigate to destination folder and click Move Here"),
  );
}

function setBulkClipboard(mode: "copy" | "move") {
  const items = selectedRowKeys.value.map((p) => ({
    sourcePath: p,
    name: p.split("/").pop() || p,
  }));
  clipboard.value = { mode, items };
  selectedRowKeys.value = [];
  message?.info(
    mode === "copy"
      ? $t("Navigate to destination folder and click Paste Copy")
      : $t("Navigate to destination folder and click Move Here"),
  );
}

async function handlePaste() {
  if (!clipboard.value) return;
  const endpoint = clipboard.value.mode === "copy" ? "/copy" : "/move";
  try {
    for (const item of clipboard.value.items) {
      const destPath = joinPath(currentPath.value, item.name);
      await http.post(`${API_BASE}${endpoint}`, {
        source: item.sourcePath,
        destination: destPath,
      });
    }
    clipboard.value = null;
    message?.success($t("Operation completed successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

// DELETE & BULK DELETE
async function handleDelete(record: FileEntry) {
  try {
    await http.delete(`${API_BASE}/delete`, {
      data: { path: getRecordPath(record) },
    });
    message?.success($t("Deleted successfully"));
    await loadFiles();
  } catch (err) {
    message?.error(getErrorMsg(err));
  }
}

function handleBulkDelete() {
  if (selectedRowKeys.value.length === 0) return;
  Modal.confirm({
    title: $t("Confirm Bulk Delete"),
    content: `${$t("Are you sure you want to delete")} ${selectedRowKeys.value.length} ${$t("selected items")}?`,
    okText: $t("Delete"),
    okType: "danger",
    cancelText: $t("Cancel"),
    onOk: async () => {
      try {
        for (const p of selectedRowKeys.value) {
          await http.delete(`${API_BASE}/delete`, { data: { path: p } });
        }
        selectedRowKeys.value = [];
        message?.success($t("Selected items deleted successfully"));
        await loadFiles();
      } catch (err) {
        message?.error(getErrorMsg(err));
      }
    },
  });
}

function enterDirectory(name: string) {
  searchQuery.value = "";
  currentPath.value = joinPath(currentPath.value, name);
  loadFiles();
}

function goTo(p: string) {
  searchQuery.value = "";
  currentPath.value = p;
  loadFiles();
}

onMounted(loadFiles);
onBeforeUnmount(() => {
  destroyEditor();
  closeMediaPreview();
});
</script>

<style scoped>
.fm-container {
  padding: 16px;
  background: var(--ant-color-bg-container);
  border-radius: var(--ant-border-radius-lg);
}

.fm-header {
  display: flex;
  flex-wrap: wrap;
  justify-content: space-between;
  align-items: center;
  gap: 12px;
  margin-bottom: 12px;
}

.fm-breadcrumb {
  cursor: pointer;
}

.fm-search-box {
  display: flex;
  align-items: center;
  gap: 8px;
}

.fm-toolbar {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  margin-bottom: 12px;
}

.fm-table {
  border-radius: var(--ant-border-radius);
}

.fm-entry {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  cursor: pointer;
  user-select: none;
}

.fm-folder {
  color: var(--ant-color-primary);
  font-weight: 500;
}

.fm-file {
  color: var(--ant-color-text);
}

.fm-subpath {
  font-size: 12px;
  color: var(--ant-color-text-secondary);
}

.fm-icon {
  font-size: 14px;
  color: var(--ant-color-text-secondary);
}

.fm-mode-tag {
  font-family: monospace;
  cursor: pointer;
}

.fm-actions {
  display: flex;
  gap: 6px;
}

.fm-form-group {
  margin-bottom: 12px;
}

.fm-form-group label {
  display: block;
  margin-bottom: 4px;
  font-weight: 500;
}

.fm-editor-hint {
  margin-bottom: 8px;
  font-size: 12px;
  color: var(--ant-color-text-secondary);
}

.fm-codemirror-wrapper {
  border: 1px solid var(--ant-color-border);
  border-radius: var(--ant-border-radius);
  overflow: hidden;
}

.fm-codemirror-wrapper :deep(.cm-editor) {
  height: 60vh;
  font-size: 13px;
}

.fm-preview-box {
  display: flex;
  justify-content: center;
  align-items: center;
  min-height: 50vh;
  background: var(--ant-color-fill-quaternary);
  border-radius: var(--ant-border-radius);
  padding: 12px;
}

.fm-preview-img {
  max-width: 100%;
  max-height: 70vh;
  object-fit: contain;
}

.fm-preview-pdf {
  width: 100%;
  height: 70vh;
  border: none;
}

.fm-error {
  margin-top: 12px;
  font-size: 12px;
  color: var(--ant-color-error-text);
}
</style>
