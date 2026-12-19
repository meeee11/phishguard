// rsrc_stub.s — creates an empty .rsrc PE section so that post-processing
// steps (icon replace, resource copy, manifest strip, digital sign) can find
// the resource directory without patching the PE after compilation.
//
// The 16 zero bytes form a valid empty IMAGE_RESOURCE_DIRECTORY structure.
// g++ will assemble and link this alongside the C++ source; no windres needed.

    .section .rsrc,"dr"
    .space 16, 0
