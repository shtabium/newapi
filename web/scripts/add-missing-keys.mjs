import fs from 'node:fs/promises'
import path from 'node:path'

const LOCALES_DIR = path.resolve('src/i18n/locales')

function stableStringify(obj) {
  return JSON.stringify(obj, null, 2) + '\n'
}

const newKeys = {
  en: {
    'Select top-up amount': 'Select top-up amount',
    Bonus: 'Bonus',
    'Custom amount': 'Custom amount',
    'Enter an amount between {{minimum}} and {{maximum}}':
      'Enter an amount between {{minimum}} and {{maximum}}',
    'Promotion bonus': 'Promotion bonus',
    'Receive {{amount}}': 'Receive {{amount}}',
  },
  zh: {
    'Select top-up amount': '选择充值金额',
    Bonus: '赠送',
    'Custom amount': '自定义金额',
    'Enter an amount between {{minimum}} and {{maximum}}':
      '请输入 {{minimum}} 至 {{maximum}} 之间的金额',
    'Promotion bonus': '活动赠送',
    'Receive {{amount}}': '到账 {{amount}}',
  },
  'zh-TW': {
    'Select top-up amount': '選擇儲值金額',
    Bonus: '贈送',
    'Custom amount': '自訂金額',
    'Enter an amount between {{minimum}} and {{maximum}}':
      '請輸入 {{minimum}} 至 {{maximum}} 之間的金額',
    'Promotion bonus': '活動贈送',
    'Receive {{amount}}': '入帳 {{amount}}',
  },
  fr: {
    'Select top-up amount': 'Choisissez un montant de recharge',
    Bonus: 'Bonus',
    'Custom amount': 'Montant personnalisé',
    'Enter an amount between {{minimum}} and {{maximum}}':
      'Saisissez un montant entre {{minimum}} et {{maximum}}',
    'Promotion bonus': 'Bonus promotionnel',
    'Receive {{amount}}': 'Vous recevez {{amount}}',
  },
  ja: {
    'Select top-up amount': 'チャージ金額を選択',
    Bonus: 'ボーナス',
    'Custom amount': '任意の金額',
    'Enter an amount between {{minimum}} and {{maximum}}':
      '{{minimum}} から {{maximum}} の間で金額を入力してください',
    'Promotion bonus': 'キャンペーンボーナス',
    'Receive {{amount}}': '{{amount}} を受け取ります',
  },
  ru: {
    'Select top-up amount': 'Выберите сумму пополнения',
    Bonus: 'Бонус',
    'Custom amount': 'Своя сумма',
    'Enter an amount between {{minimum}} and {{maximum}}':
      'Введите сумму от {{minimum}} до {{maximum}}',
    'Promotion bonus': 'Бонус по акции',
    'Receive {{amount}}': 'К зачислению {{amount}}',
  },
  vi: {
    'Select top-up amount': 'Chọn số tiền nạp',
    Bonus: 'Thưởng',
    'Custom amount': 'Số tiền tùy chỉnh',
    'Enter an amount between {{minimum}} and {{maximum}}':
      'Nhập số tiền từ {{minimum}} đến {{maximum}}',
    'Promotion bonus': 'Thưởng khuyến mãi',
    'Receive {{amount}}': 'Bạn nhận được {{amount}}',
  },
}

async function main() {
  for (const [locale, trans] of Object.entries(newKeys)) {
    const filePath = path.join(LOCALES_DIR, `${locale}.json`)
    const json = JSON.parse(await fs.readFile(filePath, 'utf8'))
    for (const [key, value] of Object.entries(trans)) {
      json.translation[key] = value
    }
    json.translation = Object.fromEntries(
      Object.entries(json.translation).sort(([a], [b]) => a.localeCompare(b))
    )
    await fs.writeFile(filePath, stableStringify(json), 'utf8')
    console.log(`${locale}: ${Object.keys(trans).length} translations applied`)
  }
}

main().catch((err) => {
  console.error(err)
  process.exitCode = 1
})
