import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { workspaceApi, type Workspace } from '@/api/wails-client'

export const useWorkspaceStore = defineStore('workspace', () => {
  const workspaces = ref<Workspace[]>([])
  const currentWorkspaceId = ref<string | null>(null)

  const currentWorkspace = computed(() => {
    if (!currentWorkspaceId.value) return null
    return workspaces.value.find(w => w.id === currentWorkspaceId.value) || null
  })

  async function loadWorkspaces() {
    try {
      const list = await workspaceApi.list()
      workspaces.value = list || []
    } catch (err) {
      console.error('Failed to load workspaces:', err)
      workspaces.value = []
    }
  }

  async function createWorkspace(path: string, _name?: string) {
    try {
      const ws = await workspaceApi.create(path)
      if (ws) {
        workspaces.value.unshift(ws)
        currentWorkspaceId.value = ws.id
      }
      return ws
    } catch (err) {
      console.error('Failed to create workspace:', err)
      throw err
    }
  }

  async function deleteWorkspace(id: string) {
    console.log('[WorkspaceStore] ====== 开始删除工作空间 ======')
    console.log('[WorkspaceStore] deleteWorkspace: id=', id)
    try {
      await workspaceApi.delete(id)
      console.log('[WorkspaceStore] API调用成功，更新本地状态')
      workspaces.value = workspaces.value.filter(w => w.id !== id)
      if (currentWorkspaceId.value === id) currentWorkspaceId.value = null
      console.log('[WorkspaceStore] ✓ 工作空间删除完成，剩余数量:', workspaces.value.length)
    } catch (err) {
      console.error('[WorkspaceStore] ✗ 删除工作空间失败:', err)
      throw err
    }
  }

  function selectWorkspace(id: string) {
    currentWorkspaceId.value = id
  }

  async function pickFolder(): Promise<string | null> {
    try {
      const result = await workspaceApi.browse()
      return result || null
    } catch (err) {
      console.error('Failed to pick folder:', err)
      return null
    }
  }

  return {
    workspaces, currentWorkspaceId, currentWorkspace,
    loadWorkspaces, createWorkspace, deleteWorkspace,
    selectWorkspace, pickFolder
  }
})
