#include <EndpointSecurity/EndpointSecurity.h>
#include <dlfcn.h>
#include <stdio.h>

typedef es_new_client_result_t (*new_descendants_client_fn)(es_client_t **, es_handler_block_t);

int main(void)
{
    new_descendants_client_fn create = (new_descendants_client_fn)dlsym(
        RTLD_DEFAULT, "es_new_descendants_client");
    if (create == NULL) {
        puts("Endpoint Security descendants client: api-unavailable");
        return 0;
    }

    es_client_t *client = NULL;
    es_new_client_result_t result = create(&client,
        ^(es_client_t *source, const es_message_t *event) {
            (void)source;
            (void)event;
        });

    if (result == ES_NEW_CLIENT_RESULT_SUCCESS) {
        es_delete_client(client);
        puts("Endpoint Security descendants client: available");
    } else if (result == ES_NEW_CLIENT_RESULT_ERR_NOT_ENTITLED) {
        puts("Endpoint Security descendants client: requires-entitlement");
    } else {
        printf("Endpoint Security descendants client: error-%d\n", result);
    }
}
