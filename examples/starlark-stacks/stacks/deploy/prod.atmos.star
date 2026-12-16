apps = module.load("../catalog/apps.star")
apps.web_app("prod", replicas=4)
