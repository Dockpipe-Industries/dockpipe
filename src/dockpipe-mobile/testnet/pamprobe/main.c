#include <pwd.h>
#include <security/pam_appl.h>
#include <stddef.h>
#include <string.h>
#include <unistd.h>

static int deny_conversation(int count, const struct pam_message **messages,
                             struct pam_response **response, void *data)
{
    (void)count;
    (void)messages;
    (void)response;
    (void)data;
    return PAM_CONV_ERR;
}

int main(int argc, char **argv)
{
    const int user_check = argc == 3 && strcmp(argv[2], "--user-auth") == 0;
    if (argc != 2 && !user_check)
        return 2;

    const struct passwd *account = getpwuid(getuid());
    if (!account)
        return 2;

    struct pam_conv conversation = {deny_conversation, NULL};
    pam_handle_t *handle = NULL;
    const char *service = user_check ? "dockpipe-user" : "dockpipe-mobile-preview";
    int status = pam_start_confdir(service, account->pw_name, &conversation, argv[1], &handle);
    if (status != PAM_SUCCESS)
        return 1;

    status = pam_authenticate(handle, PAM_SILENT | PAM_DISALLOW_NULL_AUTHTOK);
    if (user_check && status == PAM_SUCCESS)
        status = pam_acct_mgmt(handle, PAM_SILENT);

    const int end = pam_end(handle, status);
    return status == PAM_SUCCESS && end == PAM_SUCCESS ? 0 : 1;
}
