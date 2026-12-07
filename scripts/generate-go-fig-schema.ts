import { encodeBinarySchema, parseSchema, validateSchema } from '../schema/runtime'

const text = await Bun.file(
  new URL('../schema/fig.kiwi', import.meta.url)
).text()
const schema = parseSchema(text)
validateSchema(schema)
await Bun.write(
  new URL('../codec/default-schema.bin', import.meta.url),
  encodeBinarySchema(schema)
)
