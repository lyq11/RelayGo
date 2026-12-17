<template>
  <img class="model-logo" :src="src" :width="size" :height="size" alt="">
</template>
<script setup lang="ts">
import { computed } from 'vue'
import { modelCategory } from '../utils/modelCategory'
import openai from '@lobehub/icons-static-svg/icons/openai.svg'
import codex from '@lobehub/icons-static-svg/icons/codex-color.svg'
import claude from '@lobehub/icons-static-svg/icons/claude-color.svg'
import gemini from '@lobehub/icons-static-svg/icons/gemini-color.svg'
import deepseek from '@lobehub/icons-static-svg/icons/deepseek-color.svg'
import qwen from '@lobehub/icons-static-svg/icons/qwen-color.svg'
import kimi from '@lobehub/icons-static-svg/icons/kimi-color.svg'
import glm from '@lobehub/icons-static-svg/icons/zhipu-color.svg'
import grok from '@lobehub/icons-static-svg/icons/grok.svg'
import minimax from '@lobehub/icons-static-svg/icons/minimax-color.svg'
import llama from '@lobehub/icons-static-svg/icons/meta-color.svg'
import mistral from '@lobehub/icons-static-svg/icons/mistral-color.svg'
import doubao from '@lobehub/icons-static-svg/icons/doubao-color.svg'

const props=withDefaults(defineProps<{name?:string;category?:string;logo?:string;size?:number}>(),{size:26})
const icons=new Map<string,string>(Object.entries({
  GPT:openai,OpenAI:openai,Codex:codex,Claude:claude,Gemini:gemini,DeepSeek:deepseek,Qwen:qwen,
  Kimi:kimi,GLM:glm,Grok:grok,MiniMax:minimax,Llama:llama,Mistral:mistral,豆包:doubao
}))
const src=computed(()=>props.logo || icons.get(modelCategory(props.name||'')) || icons.get(props.category||'') || '/feiyu.svg')
</script>
<style scoped>
.model-logo{display:inline-block;vertical-align:middle;object-fit:contain;flex:none;border-radius:18%}
</style>
