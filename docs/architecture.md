# Architecture

GoFIG is a host-agnostic design engine. The public root package provides local FIG document operations. Codec, preparation, preview and render packages are separately importable. The canvas package hosts the same editing tools as a headless session, either locally or behind a bounded mutual-TLS gRPC stream.

## Dependency direction

`fig` -> `codec` -> `codec/kiwi`; `prepare` -> `bundle`, `codec`, `preview`, `render`; `canvas` -> `bundle`, `codec`, `prepare`, `preview`, `render`; `canvas/v1` -> `canvas/wire` and gRPC. The engine has no dependency on Peek's database, object store, user, project, model, task queue or revision packages.

## Host responsibilities

The embedding application owns authentication, project/document authorization, model calls, durable jobs, storage, revision identifiers, candidate approval and publication. GoFIG owns document semantics, editing transactions, FIG serialization, prepared-scene contracts, rendering and the remote canvas protocol.

## Runtime separation

Pure Go builds keep file operations, scene preparation and remote clients available with CGO disabled. Native rendering and Yoga layout are compiled only with `gofig_native` and CGO. The remote server is a separate executable and can be deployed independently from the host application.

## Protocol compatibility

The current prepared-bundle schema identifiers and `peek.canvas.v1.Canvas/Edit` service path are retained to read existing Peek artifacts and interoperate with deployed clients. `go_package` points to this module. Any future wire-breaking change must use a new protocol version rather than mutate field numbers or service semantics.
