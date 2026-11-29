// main.bicep — PivotPath v7.1 Azure Container Apps 灰度部署（Neon Postgres + 可选 Azure OpenAI）。
//
// 设计取舍（2026-11-17 成本优先版）：
//   - 不创建 Azure PostgreSQL：数据库用 Neon Serverless Postgres（外部 pooled 连接串，sslmode=require）。
//   - 镜像默认走 GHCR 公开镜像（ghcr.io/<owner>/pivotpath:<tag>）——ACA 无需 registry 凭据、不建 ACR；
//     私有 GHCR 才传 registryUsername/registryPassword（PAT read:packages）；USE_ACR 时才创建 ACR Basic。
//   - ACA Consumption：external ingress 8080，minReplicas=0（空闲不计费）、maxReplicas=3（防账单失控）。
//   - 密钥走 ACA secret（secure 参数注入），Key Vault 预留给后续轮换/审计（本模板不写 KV secret，避免
//     部署主体缺 Key Vault 数据面权限导致部署失败）。
//   - SQLite 不再是生产主库：container 的 /tmp/pivotpath-data 只是临时回退，重建即丢（DATABASE_URL 为准）。
//
// 部署：deploy/azure/deploy.sh，或
//   az deployment group create -g <rg> -f deploy/azure/main.bicep \
//     --parameters image=... databaseUrl=... adminToken=...
//
// 参数密钥均标 @secure()，不会出现在部署日志/ARM 历史明文里。

targetScope = 'resourceGroup'

@description('资源所在区域（默认跟随资源组）')
param location string = resourceGroup().location

@description('应用名前缀（用于命名 ACA/Log Analytics/Key Vault；建议小写字母数字，如 pivotpath）')
@minLength(2)
@maxLength(20)
param appName string = 'pivotpath'

@description('容器镜像。默认公开 GHCR 占位地址，部署时必须替换 owner/tag')
param image string = 'ghcr.io/your-github-org/pivotpath:v7.1.0'

@description('Neon pooled PostgreSQL 连接串（必须含 sslmode=require；建议 -pooler 主机）')
@secure()
param databaseUrl string

@description('后台管理 token（PIVOTPATH_ADMIN_TOKEN，建议 32 字节随机串）')
@secure()
param adminToken string

@description('可选：Tavily API Key（AI 岗位源发现；空=不启用）')
@secure()
param tavilyApiKey string = ''

@description('可选：DeepSeek API Key（回退 provider；空=不启用）')
@secure()
param deepseekApiKey string = ''

@description('可选：智谱 API Key（当前默认工作流绑定 zhipu-glm-5-3-flash，生产建议配置）')
@secure()
param zhipuApiKey string = ''

@description('可选：Azure OpenAI 接入点（https://<resource>.openai.azure.com；空=不启用）')
param azureOpenAiEndpoint string = ''

@description('可选：Azure OpenAI 部署名（与模型条目 model 字段一致；条目 model 优先）')
param azureOpenAiDeployment string = ''

@description('可选：Azure OpenAI chat/completions API 版本')
param azureOpenAiApiVersion string = '2024-10-21'

@description('可选：Azure OpenAI API Key（空=不启用）')
@secure()
param azureOpenAiApiKey string = ''

@description('是否创建 Azure Container Registry Basic（默认 false=用 GHCR 公开镜像，免 $5/月）')
param createACR bool = false

@description('ACR 名称（createACR=true 时使用；仅字母数字，5-50 位，全局唯一）')
param acrName string = take(toLower(replace('${appName}acr${uniqueString(resourceGroup().id)}', '-', '')), 50)

@description('私有镜像仓库地址（默认 ghcr.io；createACR=true 时自动用 <acr>.azurecr.io）')
param registryServer string = 'ghcr.io'

@description('私有镜像仓库用户名（公开镜像留空；私有 GHCR 填 GitHub 用户名，PAT 作密码）')
param registryUsername string = ''

@description('私有镜像仓库密码/PAT（read:packages；公开镜像留空）')
@secure()
param registryPassword string = ''

@description('Container App 最小副本数（0=空闲缩到零，冷启动 1-3s）')
@minValue(0)
@maxValue(10)
param minReplicas int = 0

@description('Container App 最大副本数（灰度默认 3，防账单失控）')
@minValue(1)
@maxValue(30)
param maxReplicas int = 3

/* ---------- 变量 ---------- */

var logAnalyticsName = '${appName}-logs'
var environmentName = '${appName}-env'
var containerAppName = '${appName}-app'
var keyVaultName = take(toLower('${appName}kv${uniqueString(resourceGroup().id)}'), 24)
var acrLoginServer = '${acrName}.azurecr.io'
var effectiveRegistryServer = createACR ? acrLoginServer : registryServer
// ACR 走 admin 凭据（deploy.sh 从 az acr credential show 注入）；GHCR 公开镜像不带凭据。
var isPrivateRegistry = createACR || !empty(registryUsername)
var effectiveAzureOpenAiVersion = empty(azureOpenAiApiVersion) ? '2024-10-21' : azureOpenAiApiVersion

/* ---------- Log Analytics ---------- */

resource logAnalytics 'Microsoft.OperationalInsights/workspaces@2023-09-01' = {
  name: logAnalyticsName
  location: location
  properties: {
    sku: {
      name: 'PerGB2018'
    }
    retentionInDays: 30
  }
}

/* ---------- Azure Container Registry（可选，默认关闭）---------- */

resource acr 'Microsoft.ContainerRegistry/registries@2023-07-01' = if (createACR) {
  name: acrName
  location: location
  sku: {
    name: 'Basic'
  }
  properties: {
    adminUserEnabled: true
  }
}

/* ---------- Key Vault（预留密钥轮换/审计；不在此写 secret）---------- */

resource keyVault 'Microsoft.KeyVault/vaults@2023-07-01' = {
  name: keyVaultName
  location: location
  properties: {
    tenantId: subscription().tenantId
    sku: {
      family: 'A'
      name: 'standard'
    }
    enableRbacAuthorization: true
    enableSoftDelete: true
    softDeleteRetentionInDays: 7
    publicNetworkAccess: 'Enabled'
    networkAcls: {
      defaultAction: 'Allow'
      bypass: 'AzureServices'
    }
  }
}

/* ---------- ACA Environment ---------- */

resource containerAppEnvironment 'Microsoft.App/managedEnvironments@2024-03-01' = {
  name: environmentName
  location: location
  properties: {
    appLogsConfiguration: {
      destination: 'log-analytics'
      logAnalyticsConfiguration: {
        customerId: logAnalytics.properties.customerId
        sharedKey: logAnalytics.listKeys().primarySharedKey
      }
    }
  }
}

/* ---------- secrets / env ---------- */

var requiredSecrets = [
  {
    name: 'database-url'
    value: databaseUrl
  }
  {
    name: 'admin-token'
    value: adminToken
  }
]

// 可选 secret 用 json('[]') 作为空数组（Bicep 类型推断对 [] 与对象数组的条件分支较严格）
var optionalSecrets = concat(
  empty(tavilyApiKey) ? json('[]') : [
    {
      name: 'tavily-api-key'
      value: tavilyApiKey
    }
  ],
  empty(deepseekApiKey) ? json('[]') : [
    {
      name: 'deepseek-api-key'
      value: deepseekApiKey
    }
  ],
  empty(zhipuApiKey) ? json('[]') : [
    {
      name: 'zhipu-api-key'
      value: zhipuApiKey
    }
  ],
  empty(azureOpenAiApiKey) ? json('[]') : [
    {
      name: 'azure-openai-api-key'
      value: azureOpenAiApiKey
    }
  ],
  isPrivateRegistry
    ? [
        {
          name: 'registry-password'
          value: registryPassword
        }
      ]
    : json('[]')
)

var baseEnv = [
  {
    name: 'DB_DRIVER'
    value: 'postgres'
  }
  {
    name: 'DATABASE_URL'
    secretRef: 'database-url'
  }
  {
    name: 'PIVOTPATH_ADMIN_TOKEN'
    secretRef: 'admin-token'
  }
  {
    name: 'PIVOTPATH_ADDR'
    value: ':8080'
  }
  {
    name: 'PIVOTPATH_CONFIG'
    value: '/app/config'
  }
  {
    name: 'PIVOTPATH_DATA'
    value: '/tmp/pivotpath-data'
  }
  {
    name: 'AZURE_OPENAI_ENDPOINT'
    value: azureOpenAiEndpoint
  }
  {
    name: 'AZURE_OPENAI_DEPLOYMENT'
    value: azureOpenAiDeployment
  }
  {
    name: 'AZURE_OPENAI_API_VERSION'
    value: effectiveAzureOpenAiVersion
  }
]

var optionalEnv = concat(
  empty(tavilyApiKey) ? json('[]') : [
    {
      name: 'TAVILY_API_KEY'
      secretRef: 'tavily-api-key'
    }
  ],
  empty(deepseekApiKey) ? json('[]') : [
    {
      name: 'DEEPSEEK_API_KEY'
      secretRef: 'deepseek-api-key'
    }
  ],
  empty(zhipuApiKey) ? json('[]') : [
    {
      name: 'ZHIPU_API_KEY'
      secretRef: 'zhipu-api-key'
    }
  ],
  empty(azureOpenAiApiKey) ? json('[]') : [
    {
      name: 'AZURE_OPENAI_API_KEY'
      secretRef: 'azure-openai-api-key'
    }
  ]
)

var containerSecrets = concat(requiredSecrets, optionalSecrets)
var containerEnv = concat(baseEnv, optionalEnv)
var registries = isPrivateRegistry
  ? [
      {
        server: effectiveRegistryServer
        username: registryUsername
        passwordSecretRef: 'registry-password'
      }
    ]
  : json('[]')

/* ---------- Container App ---------- */

resource containerApp 'Microsoft.App/containerApps@2024-03-01' = {
  name: containerAppName
  location: location
  properties: {
    managedEnvironmentId: containerAppEnvironment.id
    configuration: {
      activeRevisionsMode: 'Single'
      ingress: {
        external: true
        targetPort: 8080
        transport: 'auto'
        allowInsecure: false
        traffic: [
          {
            latestRevision: true
            weight: 100
          }
        ]
      }
      registries: registries
      secrets: containerSecrets
    }
    template: {
      containers: [
        {
          name: 'pivotpath'
          image: image
          resources: {
            cpu: json('0.5')
            memory: '1Gi'
          }
          env: containerEnv
          probes: [
            {
              type: 'Startup'
              httpGet: {
                path: '/api/health'
                port: 8080
                scheme: 'HTTP'
              }
              initialDelaySeconds: 5
              periodSeconds: 5
              timeoutSeconds: 3
              failureThreshold: 30
            }
            {
              type: 'Readiness'
              httpGet: {
                path: '/api/health'
                port: 8080
                scheme: 'HTTP'
              }
              periodSeconds: 10
              timeoutSeconds: 3
              failureThreshold: 3
            }
            {
              type: 'Liveness'
              httpGet: {
                path: '/api/health'
                port: 8080
                scheme: 'HTTP'
              }
              initialDelaySeconds: 10
              periodSeconds: 30
              timeoutSeconds: 3
              failureThreshold: 3
            }
          ]
        }
      ]
      scale: {
        minReplicas: minReplicas
        maxReplicas: maxReplicas
        rules: [
          {
            name: 'http-scaler'
            http: {
              metadata: {
                concurrentRequests: '100'
              }
            }
          }
        ]
      }
    }
  }
}

/* ---------- 输出 ---------- */

@description('Container App 公网 FQDN（https://<fqdn>）')
output containerAppFQDN string = containerApp.properties.configuration.ingress.fqdn

@description('Container App 资源名')
output containerAppName string = containerApp.name

@description('资源组')
output resourceGroupName string = resourceGroup().name

@description('镜像仓库登录地址（公开 GHCR 时为空）')
output registryServer string = isPrivateRegistry ? effectiveRegistryServer : ''

@description('ACR 登录地址（createACR=true 时有效）')
output acrLoginServer string = createACR ? acrLoginServer : ''

@description('Key Vault URI（预留密钥轮换/审计）')
output keyVaultUri string = keyVault.properties.vaultUri

@description('数据库驱动（固定 postgres；外部 Neon，不在本模板创建）')
output databaseDriver string = 'postgres'
